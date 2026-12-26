package requestauth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	tokenVersion = "v1"
	macDomain    = "mnemo.requestauth.v1"
	nonceBytes   = 16
)

// DefaultWindow bounds how long a signed request stays valid and how long its
// nonce is remembered.
const DefaultWindow = 30 * time.Second

var (
	// ErrInvalid reports a malformed token or a MAC that does not verify.
	ErrInvalid = errors.New("request authentication failed")
	// ErrMismatch reports a valid token issued for a different request.
	ErrMismatch = errors.New("request authentication does not match the request")
	// ErrExpired reports a token outside the validity window.
	ErrExpired = errors.New("request authentication expired")
	// ErrReplay reports a token that was already accepted.
	ErrReplay = errors.New("request authentication was already used")
)

// Request is what a signature binds, from the point of view of whoever builds
// or checks it. Arguments are the request payload without the credential
// itself; Omit lists argument names that must not take part in the digest.
type Request struct {
	Agent     string
	Project   string
	Action    string
	Arguments map[string]any
	Omit      []string
}

// Claims is the verified content of a token.
type Claims struct {
	Agent      string `json:"a"`
	Project    string `json:"p"`
	Subject    string `json:"s"`
	Action     string `json:"t"`
	ArgsDigest string `json:"d"`
	IssuedAt   int64  `json:"i"`
	Nonce      string `json:"n"`
}

// ArgumentsDigest returns the hex SHA-256 of the canonical JSON form of args
// without the omitted names. Both sides must obtain args through the standard
// encoding/json decoder so that numbers and keys canonicalize identically.
func ArgumentsDigest(args map[string]any, omit ...string) (string, error) {
	filtered := make(map[string]any, len(args))
	for key, value := range args {
		skip := false
		for _, name := range omit {
			if key == name {
				skip = true
				break
			}
		}
		if !skip {
			filtered[key] = value
		}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(filtered); err != nil {
		return "", fmt.Errorf("canonicalize arguments: %w", err)
	}
	sum := sha256.Sum256(bytes.TrimRight(buffer.Bytes(), "\n"))
	return hex.EncodeToString(sum[:]), nil
}

func computeMAC(key []byte, payload string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(macDomain))
	mac.Write([]byte{0})
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

// Signer issues tokens with a provisioned key.
type Signer struct {
	key  []byte
	now  func() time.Time
	rand io.Reader
}

// NewSigner returns a signer for key.
func NewSigner(key []byte) (*Signer, error) {
	if len(key) != keyBytes {
		return nil, errors.New("request authentication key has an invalid length")
	}
	return &Signer{key: append([]byte(nil), key...), now: time.Now, rand: rand.Reader}, nil
}

// Sign binds subject to the request and returns the credential.
func (s *Signer) Sign(subject string, req Request) (string, error) {
	if strings.TrimSpace(subject) == "" || req.Agent == "" || req.Project == "" || req.Action == "" {
		return "", errors.New("agent, project, action and subject are required")
	}
	digest, err := ArgumentsDigest(req.Arguments, req.Omit...)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, nonceBytes)
	if _, err := io.ReadFull(s.rand, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	claims := Claims{
		Agent: req.Agent, Project: req.Project, Subject: subject, Action: req.Action,
		ArgsDigest: digest, IssuedAt: s.now().Unix(), Nonce: base64.RawURLEncoding.EncodeToString(nonce),
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(body)
	mac := base64.RawURLEncoding.EncodeToString(computeMAC(s.key, payload))
	return tokenVersion + "." + payload + "." + mac, nil
}

// Verifier checks tokens and rejects reuse. Its nonce memory lives in the
// process: it bounds replay within one MCP connection for the validity window
// and is not shared between processes.
type Verifier struct {
	key    []byte
	window time.Duration
	now    func() time.Time
	mu     sync.Mutex
	seen   map[string]time.Time
}

// NewVerifier returns a verifier. A non-positive window uses DefaultWindow.
func NewVerifier(key []byte, window time.Duration) (*Verifier, error) {
	if len(key) != keyBytes {
		return nil, errors.New("request authentication key has an invalid length")
	}
	if window <= 0 {
		window = DefaultWindow
	}
	return &Verifier{key: append([]byte(nil), key...), window: window, now: time.Now, seen: map[string]time.Time{}}, nil
}

// Verify authenticates token against the request the caller observed. The
// token is consumed only when every check passes.
func (v *Verifier) Verify(token string, req Request) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != tokenVersion {
		return Claims{}, ErrInvalid
	}
	given, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(given, computeMAC(v.key, parts[1])) {
		return Claims{}, ErrInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalid
	}
	var claims Claims
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&claims); err != nil || strings.TrimSpace(claims.Subject) == "" || claims.Nonce == "" {
		return Claims{}, ErrInvalid
	}
	digest, err := ArgumentsDigest(req.Arguments, req.Omit...)
	if err != nil {
		return Claims{}, err
	}
	if claims.Agent != req.Agent || claims.Project != req.Project || claims.Action != req.Action ||
		!hmac.Equal([]byte(claims.ArgsDigest), []byte(digest)) {
		return Claims{}, ErrMismatch
	}
	now := v.now()
	issued := time.Unix(claims.IssuedAt, 0)
	if issued.After(now.Add(v.window)) || now.Sub(issued) > v.window {
		return Claims{}, ErrExpired
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	for nonce, expiry := range v.seen {
		if now.After(expiry) {
			delete(v.seen, nonce)
		}
	}
	if _, used := v.seen[claims.Nonce]; used {
		return Claims{}, ErrReplay
	}
	v.seen[claims.Nonce] = issued.Add(2 * v.window)
	return claims, nil
}
