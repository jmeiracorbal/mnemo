package requestauth

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, keyBytes) }

func newPair(t *testing.T) (*Signer, *Verifier, *time.Time) {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	signer, err := NewSigner(testKey(1))
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewVerifier(testKey(1), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	signer.now = func() time.Time { return now }
	verifier.now = func() time.Time { return now }
	return signer, verifier, &now
}

func baseRequest() Request {
	return Request{Agent: "cursor", Project: "project-1", Action: "mem_save",
		Arguments: map[string]any{"title": "t", "n": float64(2), "nested": map[string]any{"b": 1.0, "a": "x"}},
		Omit:      []string{"_auth"}}
}

func TestVerifyAcceptsMatchingRequest(t *testing.T) {
	signer, verifier, _ := newPair(t)
	token, err := signer.Sign("conversation-1", baseRequest())
	if err != nil {
		t.Fatal(err)
	}
	// The credential travels inside the arguments and is excluded from the digest.
	req := baseRequest()
	req.Arguments["_auth"] = token
	claims, err := verifier.Verify(token, req)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "conversation-1" || claims.Agent != "cursor" || claims.Project != "project-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestVerifyBindsEveryElementOfTheRequest(t *testing.T) {
	cases := map[string]func(*Request){
		"agent":    func(r *Request) { r.Agent = "codex" },
		"project":  func(r *Request) { r.Project = "project-2" },
		"action":   func(r *Request) { r.Action = "mem_session_summary" },
		"argument": func(r *Request) { r.Arguments["title"] = "other" },
		"added":    func(r *Request) { r.Arguments["extra"] = true },
		"removed":  func(r *Request) { delete(r.Arguments, "n") },
		"nested":   func(r *Request) { r.Arguments["nested"] = map[string]any{"a": "y", "b": 1.0} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			signer, verifier, _ := newPair(t)
			token, err := signer.Sign("conversation-1", baseRequest())
			if err != nil {
				t.Fatal(err)
			}
			req := baseRequest()
			mutate(&req)
			if _, err := verifier.Verify(token, req); !errors.Is(err, ErrMismatch) {
				t.Fatalf("got %v, want ErrMismatch", err)
			}
		})
	}
}

func TestVerifyRejectsReplay(t *testing.T) {
	signer, verifier, _ := newPair(t)
	token, _ := signer.Sign("conversation-1", baseRequest())
	if _, err := verifier.Verify(token, baseRequest()); err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(token, baseRequest()); !errors.Is(err, ErrReplay) {
		t.Fatalf("got %v, want ErrReplay", err)
	}
}

func TestRejectedRequestDoesNotConsumeTheToken(t *testing.T) {
	signer, verifier, _ := newPair(t)
	token, _ := signer.Sign("conversation-1", baseRequest())
	wrong := baseRequest()
	wrong.Project = "project-2"
	if _, err := verifier.Verify(token, wrong); !errors.Is(err, ErrMismatch) {
		t.Fatalf("got %v, want ErrMismatch", err)
	}
	if _, err := verifier.Verify(token, baseRequest()); err != nil {
		t.Fatalf("a rejected attempt must not burn the nonce: %v", err)
	}
}

func TestVerifyEnforcesTimeWindow(t *testing.T) {
	signer, verifier, now := newPair(t)
	token, _ := signer.Sign("conversation-1", baseRequest())
	*now = now.Add(31 * time.Second)
	if _, err := verifier.Verify(token, baseRequest()); !errors.Is(err, ErrExpired) {
		t.Fatalf("stale token: got %v, want ErrExpired", err)
	}

	signer, verifier, now = newPair(t)
	signer.now = func() time.Time { return now.Add(45 * time.Second) }
	future, _ := signer.Sign("conversation-1", baseRequest())
	if _, err := verifier.Verify(future, baseRequest()); !errors.Is(err, ErrExpired) {
		t.Fatalf("future token: got %v, want ErrExpired", err)
	}
}

func TestNonceMemoryOutlivesTheValidityWindow(t *testing.T) {
	signer, verifier, now := newPair(t)
	token, _ := signer.Sign("conversation-1", baseRequest())
	if _, err := verifier.Verify(token, baseRequest()); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(29 * time.Second) // still valid, nonce must still be remembered
	if _, err := verifier.Verify(token, baseRequest()); !errors.Is(err, ErrReplay) {
		t.Fatalf("got %v, want ErrReplay", err)
	}
	*now = now.Add(2 * time.Minute)
	signer.now = func() time.Time { return *now }
	other, _ := signer.Sign("conversation-1", baseRequest())
	if _, err := verifier.Verify(other, baseRequest()); err != nil {
		t.Fatal(err)
	}
	if len(verifier.seen) != 1 {
		t.Fatalf("expired nonces must be pruned, have %d", len(verifier.seen))
	}
}

func TestVerifyRejectsForgedAndMalformedTokens(t *testing.T) {
	signer, verifier, _ := newPair(t)
	good, _ := signer.Sign("conversation-1", baseRequest())
	parts := strings.Split(good, ".")

	otherKey, _ := NewSigner(testKey(2))
	otherKey.now = signer.now
	foreign, _ := otherKey.Sign("conversation-1", baseRequest())

	cases := map[string]string{
		"empty":         "",
		"wrong version": "v2." + parts[1] + "." + parts[2],
		"missing mac":   parts[0] + "." + parts[1],
		"tampered body": parts[0] + "." + parts[1][:len(parts[1])-2] + "AA." + parts[2],
		"tampered mac":  parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-2] + "AA",
		"foreign key":   foreign,
		"plain subject": "conversation-1",
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := verifier.Verify(token, baseRequest()); !errors.Is(err, ErrInvalid) {
				t.Fatalf("got %v, want ErrInvalid", err)
			}
		})
	}
}

func TestSignRequiresEveryIdentifyingField(t *testing.T) {
	signer, _, _ := newPair(t)
	for name, mutate := range map[string]func(*Request) string{
		"subject": func(*Request) string { return " " },
		"agent":   func(r *Request) string { r.Agent = ""; return "s" },
		"project": func(r *Request) string { r.Project = ""; return "s" },
		"action":  func(r *Request) string { r.Action = ""; return "s" },
	} {
		req := baseRequest()
		subject := mutate(&req)
		if _, err := signer.Sign(subject, req); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestArgumentsDigestIsCanonical(t *testing.T) {
	a, _ := ArgumentsDigest(map[string]any{"b": 1.0, "a": []any{"x", map[string]any{"z": 1.0, "y": 2.0}}})
	b, _ := ArgumentsDigest(map[string]any{"a": []any{"x", map[string]any{"y": 2.0, "z": 1.0}}, "b": 1.0})
	if a != b {
		t.Fatal("key order must not change the digest")
	}
	empty, _ := ArgumentsDigest(nil)
	zero, _ := ArgumentsDigest(map[string]any{})
	if empty != zero {
		t.Fatal("nil and empty arguments must digest equally")
	}
	withCarrier, _ := ArgumentsDigest(map[string]any{"a": 1.0, "_auth": "x"}, "_auth")
	without, _ := ArgumentsDigest(map[string]any{"a": 1.0})
	if withCarrier != without {
		t.Fatal("omitted names must not take part in the digest")
	}
	html, _ := ArgumentsDigest(map[string]any{"a": "<b>&"})
	if html == "" {
		t.Fatal("html characters must be digested as written")
	}
}

func TestVerifierIsSafeForConcurrentUse(t *testing.T) {
	signer, verifier, _ := newPair(t)
	token, _ := signer.Sign("conversation-1", baseRequest())
	var wg sync.WaitGroup
	results := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := verifier.Verify(token, baseRequest())
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("exactly one concurrent use may succeed, got %d", accepted)
	}
}

func TestEnsureKeyProvisionsOnceWithPrivatePermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path, err := EnsureKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key must be 0600: %v %v", info, err)
	}
	first, err := LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureKey(dir); err != nil {
		t.Fatal(err)
	}
	second, _ := LoadKey(dir)
	if !bytes.Equal(first, second) {
		t.Fatal("EnsureKey must not rotate an existing key")
	}
}

func TestEnsureKeyIsSafeAcrossConcurrentProcesses(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := EnsureKey(dir); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := LoadKey(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != KeyFilename {
		t.Fatalf("key provisioning left unexpected files: %v", entries)
	}
}

func TestLoadKeyRejectsUnsafeOrInvalidKeys(t *testing.T) {
	if _, err := LoadKey(t.TempDir()); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("got %v, want ErrKeyMissing", err)
	}
	if _, err := LoadKey("relative"); err == nil {
		t.Fatal("relative data directory must be rejected")
	}
	for name, setup := range map[string]func(string){
		"open permissions": func(p string) {
			_ = os.WriteFile(p, []byte(strings.Repeat("ab", keyBytes)), 0o644)
			_ = os.Chmod(p, 0o644)
		},
		"not hex":      func(p string) { _ = os.WriteFile(p, []byte(strings.Repeat("zz", keyBytes)), 0o600) },
		"wrong length": func(p string) { _ = os.WriteFile(p, []byte("abcd"), 0o600) },
		"directory":    func(p string) { _ = os.Mkdir(p, 0o700) },
		"symlink": func(p string) {
			target := p + ".target"
			_ = os.WriteFile(target, []byte(strings.Repeat("ab", keyBytes)), 0o600)
			_ = os.Symlink(target, p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			setup(filepath.Join(dir, KeyFilename))
			if _, err := LoadKey(dir); err == nil || errors.Is(err, ErrKeyMissing) {
				t.Fatalf("got %v, want a validation error", err)
			}
			if _, err := EnsureKey(dir); err == nil {
				t.Fatal("EnsureKey must not overwrite or repair an unsafe key")
			}
		})
	}
}
