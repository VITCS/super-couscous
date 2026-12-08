package scm

import (
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNetPolicy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))

	get := func(p NetPolicy, url string) error {
		res, err := p.Client().Get(url)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	if err := get(NetPolicy{}, srv.URL); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("default policy must refuse loopback, got %v", err)
	}
	_, loop, _ := net.ParseCIDR("127.0.0.0/8")
	if err := get(NetPolicy{Nets: []*net.IPNet{loop}}, srv.URL); err != nil {
		t.Fatalf("trusted network should be reachable: %v", err)
	}
	if err := get(NetPolicy{Hosts: []string{"localhost"}}, "http://localhost:"+port); err != nil {
		t.Fatalf("trusted host name should be reachable: %v", err)
	}
	if err := get(NetPolicy{Hosts: []string{"other.internal"}}, "http://localhost:"+port); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("untrusted host must still be refused, got %v", err)
	}
	_, linkLocal, _ := net.ParseCIDR("169.254.0.0/16")
	p := NetPolicy{Nets: []*net.IPNet{linkLocal}}
	if p.ipAllowed(net.ParseIP("169.254.169.254"), true) {
		t.Fatal("the cloud metadata address must never be allowed")
	}

	hosts, nets, err := ParseTrusted("gitlab.corp.example, *.git.internal 10.20.0.0/16,192.168.1.5")
	if err != nil || len(hosts) != 2 || len(nets) != 2 {
		t.Fatalf("ParseTrusted: %v %v %v", hosts, nets, err)
	}
	pol := NetPolicy{Hosts: hosts, Nets: nets}
	for host, want := range map[string]bool{"gitlab.corp.example": true, "GitLab.Corp.Example.": true, "a.git.internal": true, "git.internal.evil.com": false, "corp.example": false} {
		if pol.HostTrusted(host) != want {
			t.Errorf("HostTrusted(%s) != %v", host, want)
		}
	}
	if !pol.ipAllowed(net.ParseIP("10.20.3.4"), false) || pol.ipAllowed(net.ParseIP("10.21.0.1"), false) || !pol.ipAllowed(net.ParseIP("8.8.8.8"), false) {
		t.Error("network trust is wrong")
	}
	if _, _, err := ParseTrusted("https://gitlab.corp.example"); err == nil {
		t.Error("a URL is not a host name")
	}
	if _, _, err := ParseTrusted("10.0.0.0/99"); err == nil {
		t.Error("bad CIDR should fail")
	}

	// https only, unless the host is trusted and http is explicitly allowed
	if _, err := pol.ValidateBaseURL("http://gitlab.corp.example"); err == nil {
		t.Error("http needs AllowHTTP")
	}
	pol.AllowHTTP = true
	if u, err := pol.ValidateBaseURL("http://gitlab.corp.example/"); err != nil || u != "http://gitlab.corp.example" {
		t.Errorf("trusted http: %s %v", u, err)
	}
	if _, err := pol.ValidateBaseURL("http://gitlab.example.com"); err == nil {
		t.Error("untrusted http must be refused even with AllowHTTP")
	}
}

func TestNetPolicyCustomCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	_, loop, _ := net.ParseCIDR("127.0.0.0/8")
	if _, err := (NetPolicy{Nets: []*net.IPNet{loop}}).Client().Get(srv.URL); err == nil {
		t.Fatal("a certificate from an unknown CA must be rejected")
	}
	pool, err := LoadCAs(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := (NetPolicy{Nets: []*net.IPNet{loop}, RootCAs: pool}).Client().Get(srv.URL)
	if err != nil {
		t.Fatalf("with the internal CA the server should be trusted: %v", err)
	}
	res.Body.Close()
	if _, err := LoadCAs([]byte("not a pem")); err == nil {
		t.Error("empty CA bundle should fail")
	}
}
