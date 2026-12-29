package domain

import "testing"

func TestOrphanOwnershipIdentities(t *testing.T) {
	token := func(instance string, pid int64, session string) string {
		t.Helper()
		value, err := OrphanSessionToken(instance, pid, session)
		if err != nil || len(value) != 64 {
			t.Fatalf("invalid ownership token: %q (%v)", value, err)
		}
		return value
	}
	first := token("instance", 100, "session")
	if again := token("instance", 100, "session"); again != first {
		t.Fatal("ownership token is not stable")
	}
	second := token("instance", 100, "successor")
	for _, changed := range []string{
		second, token("other-instance", 100, "session"),
		token("instance", 200, "session"),
	} {
		if changed == first {
			t.Fatal("ownership token did not distinguish changed ownership")
		}
	}
	request := func(instance string, pid int64, tokens ...string) string {
		t.Helper()
		id, err := OrphanCloseRequestID(instance, pid, tokens)
		if err != nil || id == "" {
			t.Fatalf("invalid closure identity: %q (%v)", id, err)
		}
		return id
	}
	original := request("instance", 100, first)
	if request("instance", 100, first) != original {
		t.Fatal("closure identity is not stable")
	}
	for _, changed := range []string{
		request("instance", 100, second),
		request("instance", 100, first, second),
		request("instance", 200, first),
		request("other-instance", 100, first),
	} {
		if changed == original {
			t.Fatal("closure identity did not distinguish changed observations")
		}
	}
}
