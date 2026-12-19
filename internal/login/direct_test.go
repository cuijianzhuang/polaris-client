package login

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakePortal implements the three portal endpoints the in-app
// sign-in drives and records what it received.
func fakePortal(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	mux := http.NewServeMux()
	guard := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Polaris-Portal") != "1" {
			seen = append(seen, "missing portal header on "+r.URL.Path)
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
			return false
		}
		return true
	}
	mux.HandleFunc("/u/password/login", func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, "password:"+body["username"])
		if body["password"] != "s3cret" {
			http.Error(w, `{"error":"用户名或密码不正确"}`, http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "polaris_portal", Value: "tok", Path: "/u"})
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/u/email/code", func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		seen = append(seen, "code-sent")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/u/email/verify", func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, "verify:"+body["code"])
		if body["code"] != "123456" {
			http.Error(w, `{"error":"验证码不正确"}`, http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "polaris_portal", Value: "tok", Path: "/u"})
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/u/wg-client/authorize/confirm", func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		if _, err := r.Cookie("polaris_portal"); err != nil {
			seen = append(seen, "confirm without session")
			http.Error(w, `{"error":"请先登录用户中心"}`, http.StatusUnauthorized)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, "confirm:"+body["deviceName"]+":"+body["publicKey"])
		_, _ = w.Write([]byte(`{"code":"AUTH-CODE-1"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestDirectPasswordFlow(t *testing.T) {
	srv, seen := fakePortal(t)
	ctx := context.Background()
	p := NewPortal(srv.URL)
	if err := p.PasswordLogin(ctx, "alice", "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err := p.PasswordLogin(ctx, "alice", "s3cret"); err != nil {
		t.Fatalf("password login: %v", err)
	}
	code, err := p.AuthorizeConfirm(ctx, "alice-pc", "darwin", "PUBKEY")
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if code != "AUTH-CODE-1" {
		t.Fatalf("code = %q", code)
	}
	want := []string{"password:alice", "password:alice", "confirm:alice-pc:PUBKEY"}
	if len(*seen) != len(want) {
		t.Fatalf("seen = %v", *seen)
	}
	for i := range want {
		if (*seen)[i] != want[i] {
			t.Fatalf("seen[%d] = %q, want %q (all: %v)", i, (*seen)[i], want[i], *seen)
		}
	}
}

func TestDirectEmailFlow(t *testing.T) {
	srv, _ := fakePortal(t)
	ctx := context.Background()
	p := NewPortal(srv.URL)
	if _, err := p.AuthorizeConfirm(ctx, "pc", "darwin", "K"); err == nil {
		t.Fatal("confirm without a session was accepted")
	}
	if err := p.EmailCode(ctx, "a@b.c"); err != nil {
		t.Fatalf("email code: %v", err)
	}
	if err := p.EmailVerify(ctx, "a@b.c", "000000"); err == nil {
		t.Fatal("wrong code accepted")
	}
	if err := p.EmailVerify(ctx, "a@b.c", "123456"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	code, err := p.AuthorizeConfirm(ctx, "pc", "darwin", "K")
	if err != nil || code != "AUTH-CODE-1" {
		t.Fatalf("confirm after verify: %q, %v", code, err)
	}
}
