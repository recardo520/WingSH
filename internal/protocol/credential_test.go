package protocol

import "testing"

func TestCredentialUsesRejectUnsafeTargetsAndHeaders(t *testing.T) {
	good := CredentialUse{Kind: "http", Environment: "test", Key: "TOKEN", URL: "https://example.test/path", Auth: "bearer", Method: "GET"}
	for _, tc := range []func(*CredentialUse){
		func(p *CredentialUse) { p.URL = "http://example.test" }, func(p *CredentialUse) { p.URL = "https://user:pass@example.test" },
		func(p *CredentialUse) { p.Headers = map[string]string{"aUtHoRiZaTiOn": "hidden"} }, func(p *CredentialUse) { p.Headers = map[string]string{"X-Test": "a\r\nb"} },
		func(p *CredentialUse) { p.Auth = "ambient" }, func(p *CredentialUse) { p.Statement = "select 1" },
		func(p *CredentialUse) { p.User = "ignored-user" },
	} {
		p := good
		tc(&p)
		if p.Validate() == nil {
			t.Fatal("unsafe credential request accepted")
		}
	}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	pg := CredentialUse{Kind: "postgres", Environment: "test", Key: "PASSWORD", URL: "postgresql://db.example.test/app", User: "app", Statement: "select 1"}
	if err := pg.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"postgresql://db.example.test/app?sslmode=disable", "postgresql://user:password@db.example.test/app", "postgresql://db.example.test/"} {
		pg.URL = target
		if pg.Validate() == nil {
			t.Fatal("unsafe PostgreSQL target accepted")
		}
	}
}

func TestAccountPasswordReferencesDoNotRequirePublicUsernames(t *testing.T) {
	for _, operation := range []CredentialUse{
		{Kind: "http", Environment: "test", Key: "ACCOUNT", URL: "https://example.test", Auth: "basic", Method: "GET"},
		{Kind: "postgres", Environment: "test", Key: "ACCOUNT", URL: "postgresql://db.example.test/app", Statement: "SELECT 1"},
	} {
		if err := operation.Validate(); err != nil {
			t.Fatal("account reference required plaintext identity", err)
		}
	}
	local := SecretManifest{Environment: "test", Items: []SecretItem{{Key: "ACCOUNT", Type: "account_password", Purpose: "business authentication"}}}
	if err := local.Validate(); err != nil {
		t.Fatal("account provisioning was rejected", err)
	}
	local.Items[0].Target = SecretTarget{Kind: "file", Path: "/srv/account.json"}
	if local.Validate() == nil {
		t.Fatal("account provisioning accepted implicit file deployment")
	}
}
