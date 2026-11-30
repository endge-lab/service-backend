package config

import (
	"strings"
	"testing"

	kitconfig "github.com/endge-lab/service-kit-go/config"
)

func TestOIDCIssuerListConfiguration(t *testing.T) {
	t.Setenv("AUTH_MODE", "oidc")
	for _, key := range []string{"AUTH_PROVIDER_ID", "AUTH_ISSUER", "AUTH_JWKS_URL", "AUTH_ALLOWED_AUDIENCES", "AUTH_PLATFORM_ADMIN_SUBJECTS", "AUTH_PLATFORM_ADMIN_GROUPS"} {
		t.Setenv(key, "")
	}
	const issuers = `[
		{"providerId":"primary","issuer":"https://login.example.test/first","jwksUrl":"https://login.example.test/first/keys","allowedAudiences":["primary-app"]},
		{"providerId":"secondary","issuer":"https://login.example.test/second","jwksUrl":"https://login.example.test/second/keys","allowedAudiences":["secondary-app"]}
	]`
	base := &kitconfig.ServiceConfig{}
	t.Setenv("AUTH_OIDC_ISSUERS", issuers)
	identity, err := loadIdentityConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	if got := identity.TrustedIssuers(); len(got) != 2 || got[1].ProviderID != "secondary" || got[1].AllowedAudiences[0] != "secondary-app" {
		t.Fatalf("trusted issuers did not retain their configuration: %v", got)
	}
	for name, invalid := range map[string]string{
		"empty":              "[]",
		"null":               "null",
		"duplicate issuer":   strings.Replace(issuers, "https://login.example.test/second\"", "https://login.example.test/first\"", 1),
		"duplicate provider": strings.Replace(issuers, `"providerId":"secondary"`, `"providerId":"primary"`, 1),
		"missing keys URL":   strings.Replace(issuers, `"jwksUrl":"https://login.example.test/second/keys",`, "", 1),
		"blank audience":     strings.Replace(issuers, "secondary-app", " ", 1),
		"unknown field":      strings.Replace(issuers, "jwksUrl", "jwks", 1),
		"trailing value":     issuers + "[]",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("AUTH_OIDC_ISSUERS", invalid)
			if _, err := loadIdentityConfig(base); err == nil {
				t.Fatal("invalid issuer list was accepted")
			}
		})
	}
	t.Setenv("AUTH_PLATFORM_ADMIN_GROUPS", "admins")
	if _, err := loadIdentityConfig(base); err == nil {
		t.Fatal("unscoped administrator configuration was accepted with an issuer list")
	}
}
