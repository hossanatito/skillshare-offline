package license

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer answers the way license-server does, for one key.
type fakeServer struct {
	t    *testing.T
	priv ed25519.PrivateKey
	key  string

	mu       sync.Mutex
	limit    int
	used     map[string]bool
	status   string // "" is active
	tamper   func(*Claims)
	requests []string
}

func newFake(t *testing.T) (*fakeServer, ed25519.PublicKey, *httptest.Server) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeServer{t: t, priv: priv, key: "SSO-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE", limit: 2, used: map[string]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, pub, srv
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req map[string]string
	json.NewDecoder(r.Body).Decode(&req)
	action := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	f.requests = append(f.requests, action)
	fail := func(status int, code string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": code, "message": code})
	}
	if req["key"] != f.key {
		fail(404, "invalid_key")
		return
	}
	if f.status != "" {
		fail(403, f.status)
		return
	}
	if action == "deactivate" {
		w.Write([]byte(`{"ok":true}`))
		return
	}
	limit := f.limit
	c := Claims{V: 1, LicenseID: "lic1", Key: f.key, DeviceID: req["device_id"], Plan: "monthly",
		Quota: Quota{Limit: &limit, Period: "day"}, IssuedAt: time.Now().UnixMilli(),
		Expires: time.Now().Add(24 * time.Hour).UnixMilli(), Nonce: req["nonce"]}
	if action == "consume" {
		item := req["item"]
		if !f.used[item] && len(f.used) >= f.limit {
			fail(429, "quota_exceeded")
			return
		}
		f.used[item] = true
		c.Item, c.Counted = item, true
	}
	c.Quota.Used = len(f.used)
	if f.tamper != nil {
		f.tamper(&c)
	}
	raw, _ := json.Marshal(c)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := base64.RawURLEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(payload)))
	json.NewEncoder(w).Encode(map[string]string{"token": payload + "." + sig})
}

func manager(t *testing.T, srv *httptest.Server, pub ed25519.PublicKey, file string, machine string) *Manager {
	if file == "" {
		file = filepath.Join(t.TempDir(), "license.json")
	}
	return New(Options{
		Server: srv.URL, PublicKey: pub, File: file, Version: "test",
		MachineID: func() (string, error) { return machine, nil },
	})
}

func TestActivateConsumeAndQuota(t *testing.T) {
	_, pub, srv := newFake(t)
	ctx := context.Background()
	m := manager(t, srv, pub, "", "machine-1")

	if st := m.Status(); st.Active || !errors.Is(m.Require(ctx), ErrNotActivated) {
		t.Fatalf("fresh install is active: %+v", st)
	}
	if _, err := m.Activate(ctx, "sso-aaaaa-bbbbb-ccccc-ddddd-wrong"); err == nil {
		t.Fatal("a wrong key activated")
	}
	st, err := m.Activate(ctx, " sso-aaaaa-bbbbb-ccccc-ddddd-eeeee ")
	if err != nil || !st.Active {
		t.Fatalf("activate: %+v, %v", st, err)
	}
	if st.Key != "SSO-•••••-•••••-•••••-•••••-EEEEE" {
		t.Errorf("masked key = %q", st.Key)
	}
	for _, item := range []string{"class:1", "class:2", "class:1"} {
		if _, err := m.Consume(ctx, item); err != nil {
			t.Fatalf("consume %s: %v", item, err)
		}
	}
	_, err = m.Consume(ctx, "class:3")
	var se *ServerError
	if !errors.As(err, &se) || se.Code != "quota_exceeded" {
		t.Fatalf("over the limit: %v", err)
	}
	if !m.Status().Active {
		t.Error("a used-up quota deactivated the app")
	}
}

func TestForgedAndReplayedAnswersAreRefused(t *testing.T) {
	f, pub, srv := newFake(t)
	ctx := context.Background()
	m := manager(t, srv, pub, "", "machine-1")
	if _, err := m.Activate(ctx, f.key); err != nil {
		t.Fatal(err)
	}

	f.tamper = func(c *Claims) { c.Nonce = "replayed-nonce-from-before" }
	if _, err := m.Consume(ctx, "class:1"); !errors.Is(err, ErrBadToken) {
		t.Errorf("replayed answer: %v", err)
	}
	f.tamper = func(c *Claims) { c.DeviceID = "someone-else" }
	if _, err := m.Refresh(ctx); !errors.Is(err, ErrBadToken) {
		t.Errorf("other device's answer: %v", err)
	}
	f.tamper = func(c *Claims) { c.Item = "class:other" }
	if _, err := m.Consume(ctx, "class:1"); !errors.Is(err, ErrBadToken) {
		t.Errorf("answer for another item: %v", err)
	}

	// A server with another key: everything it says is refused.
	otherPub, _, _ := ed25519.GenerateKey(nil)
	f.tamper = nil
	fake := New(Options{Server: srv.URL, PublicKey: otherPub, File: filepath.Join(t.TempDir(), "l.json"),
		MachineID: func() (string, error) { return "machine-1", nil }})
	if _, err := fake.Activate(ctx, f.key); !errors.Is(err, ErrBadToken) {
		t.Errorf("answer signed with another key: %v", err)
	}
}

func TestActivationStaysOnItsComputer(t *testing.T) {
	f, pub, srv := newFake(t)
	file := filepath.Join(t.TempDir(), "license.json")
	if _, err := manager(t, srv, pub, file, "machine-1").Activate(context.Background(), f.key); err != nil {
		t.Fatal(err)
	}
	if !manager(t, srv, pub, file, "machine-1").Status().Active {
		t.Error("the activation was not kept")
	}
	// The same file on another machine.
	if st := manager(t, srv, pub, file, "machine-2").Status(); st.Active {
		t.Error("a copied activation file works on another computer")
	}
}

func TestStoredTokenTamperingAndClock(t *testing.T) {
	f, pub, srv := newFake(t)
	file := filepath.Join(t.TempDir(), "license.json")
	m := manager(t, srv, pub, file, "machine-1")
	if _, err := m.Activate(context.Background(), f.key); err != nil {
		t.Fatal(err)
	}

	// Edited claims break the signature.
	m.mu.Lock()
	payload, sig, _ := strings.Cut(m.st.Token, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	edited := strings.Replace(string(raw), `"exp":`, `"exp":9`, 1)
	m.st.Token = base64.RawURLEncoding.EncodeToString([]byte(edited)) + "." + sig
	m.mu.Unlock()
	if m.Status().Active {
		t.Error("an edited token is accepted")
	}

	// A clock turned back to before the server's last answer.
	m2 := manager(t, srv, pub, "", "machine-1")
	if _, err := m2.Activate(context.Background(), f.key); err != nil {
		t.Fatal(err)
	}
	m2.o.Now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	if st := m2.Status(); st.Active || st.Problem != ErrClockBehind.Error() {
		t.Errorf("clock turned back: %+v", st)
	}
	// And one turned forward past the token's life needs the server again.
	m2.o.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if m2.Status().Active {
		t.Error("a token past its life is accepted")
	}
}

func TestRevokedLicenseStopsTheApp(t *testing.T) {
	f, pub, srv := newFake(t)
	ctx := context.Background()
	m := manager(t, srv, pub, "", "machine-1")
	if _, err := m.Activate(ctx, f.key); err != nil {
		t.Fatal(err)
	}
	f.status = "license_suspended"
	if _, err := m.Consume(ctx, "class:1"); err == nil {
		t.Fatal("a suspended license downloads")
	}
	if st := m.Status(); st.Active || st.Problem == "" {
		t.Errorf("after suspension: %+v", st)
	}
	f.status = ""
	if err := m.Require(ctx); err != nil {
		t.Errorf("reinstated license: %v", err)
	}
	if err := m.Deactivate(ctx); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(m.Require(ctx), ErrNotActivated) {
		t.Error("still active after deactivating")
	}
}

func TestUnconfiguredBuildCantBeUsed(t *testing.T) {
	m := New(Options{File: filepath.Join(t.TempDir(), "l.json")})
	if !errors.Is(m.Require(context.Background()), ErrNotConfigured) {
		t.Error("a build without a license server works")
	}
	if _, err := m.Activate(context.Background(), "SSO-X"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("activate: %v", err)
	}
}

func TestDeviceIDFallsBackToInstallID(t *testing.T) {
	none := func() (string, error) { return "", errors.New("none") }
	a, b := deviceID(none, "one"), deviceID(none, "two")
	if a == b || len(a) != 32 {
		t.Errorf("fallback ids %q %q", a, b)
	}
	m := func() (string, error) { return "ABC\n", nil }
	if deviceID(m, "one") != deviceID(m, "two") {
		t.Error("the machine id doesn't decide the device id")
	}
}
