package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	kitconfig "github.com/endge-lab/service-kit-go/config"
)

const (
	IdentityModeOIDC = "oidc"
	IdentityModeDev  = "dev"
)

// IdentityConfig belongs to this service because login policy is part of the
// Configurator backend, not a reusable service-kit concern.
type IdentityConfig struct {
	Mode                  string
	ProviderID            string
	Issuer                string
	JWKSURL               string
	AllowedAudiences      []string
	AllowedAlgorithms     []string
	UsernameClaim         string
	DisplayNameClaim      string
	GroupsClaim           string
	PlatformAdminSubjects []string
	PlatformAdminGroups   []string
	OIDCIssuers           []OIDCIssuer `json:",omitempty"`
	DevSubject            string
	DevUsername           string
	DevDisplayName        string
	DevPlatformAdmin      bool
}

type OIDCIssuer struct {
	ProviderID            string   `json:"providerId"`
	Issuer                string   `json:"issuer"`
	JWKSURL               string   `json:"jwksUrl"`
	AllowedAudiences      []string `json:"allowedAudiences"`
	PlatformAdminSubjects []string `json:"platformAdminSubjects,omitempty"`
	PlatformAdminGroups   []string `json:"platformAdminGroups,omitempty"`
}

func (c IdentityConfig) TrustedIssuers() []OIDCIssuer {
	if c.OIDCIssuers != nil {
		return c.OIDCIssuers
	}
	return []OIDCIssuer{{
		ProviderID: c.ProviderID, Issuer: c.Issuer, JWKSURL: c.JWKSURL,
		AllowedAudiences: c.AllowedAudiences, PlatformAdminSubjects: c.PlatformAdminSubjects,
		PlatformAdminGroups: c.PlatformAdminGroups,
	}}
}

func loadIdentityConfig(base *kitconfig.ServiceConfig) (IdentityConfig, error) {
	identity := IdentityConfig{
		Mode:                  env("AUTH_MODE", modeDefault(base.App.IsProduction())),
		ProviderID:            env("AUTH_PROVIDER_ID", "primary"),
		Issuer:                env("AUTH_ISSUER", base.Auth.Issuer),
		JWKSURL:               env("AUTH_JWKS_URL", legacyJWKSURL(base.Auth)),
		AllowedAudiences:      csv(env("AUTH_ALLOWED_AUDIENCES", base.Auth.AllowedAudiences)),
		AllowedAlgorithms:     csv(env("AUTH_ALLOWED_ALGORITHMS", "RS256")),
		UsernameClaim:         env("AUTH_USERNAME_CLAIM", "preferred_username"),
		DisplayNameClaim:      env("AUTH_DISPLAY_NAME_CLAIM", "name"),
		GroupsClaim:           env("AUTH_GROUPS_CLAIM", "groups"),
		PlatformAdminSubjects: csv(os.Getenv("AUTH_PLATFORM_ADMIN_SUBJECTS")),
		PlatformAdminGroups:   csv(os.Getenv("AUTH_PLATFORM_ADMIN_GROUPS")),
		DevSubject:            env("AUTH_DEV_SUBJECT", "developer"),
		DevUsername:           env("AUTH_DEV_USERNAME", "developer"),
		DevDisplayName:        env("AUTH_DEV_DISPLAY_NAME", "Endge Developer"),
		DevPlatformAdmin:      envBool("AUTH_DEV_PLATFORM_ADMIN", true),
	}
	if raw, configured := os.LookupEnv("AUTH_OIDC_ISSUERS"); configured {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&identity.OIDCIssuers); err != nil {
			return IdentityConfig{}, fmt.Errorf("AUTH_OIDC_ISSUERS must be a JSON array of trusted issuers")
		}
		if decoder.Decode(new(any)) != io.EOF || len(identity.OIDCIssuers) == 0 {
			return IdentityConfig{}, fmt.Errorf("AUTH_OIDC_ISSUERS must contain one nonempty JSON array")
		}
		for _, key := range []string{"AUTH_PROVIDER_ID", "AUTH_ISSUER", "AUTH_JWKS_URL", "AUTH_ALLOWED_AUDIENCES", "AUTH_PLATFORM_ADMIN_SUBJECTS", "AUTH_PLATFORM_ADMIN_GROUPS"} {
			if strings.TrimSpace(os.Getenv(key)) != "" {
				return IdentityConfig{}, fmt.Errorf("%s must be configured per issuer in AUTH_OIDC_ISSUERS", key)
			}
		}
	}
	if err := identity.Validate(base.App.IsProduction()); err != nil {
		return IdentityConfig{}, err
	}
	return identity, nil
}

func legacyJWKSURL(value kitconfig.ServiceAuthConfig) string {
	if strings.TrimSpace(value.ServiceURL) == "" {
		return ""
	}
	return value.JWKSURL()
}

func (c IdentityConfig) Validate(production bool) error {
	switch c.Mode {
	case IdentityModeOIDC:
		if len(c.TrustedIssuers()) == 0 || len(c.AllowedAlgorithms) == 0 {
			return fmt.Errorf("OIDC auth configuration is incomplete")
		}
		providers := make(map[string]bool)
		issuers := make(map[string]bool)
		for _, issuer := range c.TrustedIssuers() {
			if issuer.ProviderID == "" || issuer.Issuer == "" || issuer.JWKSURL == "" || len(issuer.AllowedAudiences) == 0 {
				return fmt.Errorf("OIDC auth configuration is incomplete")
			}
			if providers[issuer.ProviderID] || issuers[issuer.Issuer] {
				return fmt.Errorf("OIDC provider IDs and issuers must be unique")
			}
			if c.OIDCIssuers != nil {
				if issuer.ProviderID != strings.TrimSpace(issuer.ProviderID) {
					return fmt.Errorf("OIDC provider ID must not contain surrounding whitespace")
				}
				if err := validateAuthHTTPURL("OIDC issuer", issuer.Issuer, production, false); err != nil {
					return err
				}
				if err := validateAuthHTTPURL("OIDC JWKS URL", issuer.JWKSURL, production, false); err != nil {
					return err
				}
				for _, audience := range issuer.AllowedAudiences {
					if strings.TrimSpace(audience) == "" || audience != strings.TrimSpace(audience) {
						return fmt.Errorf("OIDC audiences must be nonempty and contain no surrounding whitespace")
					}
				}
			}
			providers[issuer.ProviderID] = true
			issuers[issuer.Issuer] = true
		}
		for _, algorithm := range c.AllowedAlgorithms {
			upper := strings.ToUpper(strings.TrimSpace(algorithm))
			if upper == "NONE" || strings.HasPrefix(upper, "HS") {
				return fmt.Errorf("AUTH_ALLOWED_ALGORITHMS contains forbidden algorithm %q", algorithm)
			}
		}
	case IdentityModeDev:
		if c.OIDCIssuers != nil {
			return fmt.Errorf("AUTH_OIDC_ISSUERS requires AUTH_MODE=oidc")
		}
		if production {
			return fmt.Errorf("AUTH_MODE=dev is forbidden in production")
		}
		if c.DevSubject == "" {
			return fmt.Errorf("AUTH_DEV_SUBJECT is required in dev mode")
		}
	default:
		return fmt.Errorf("AUTH_MODE must be oidc or dev")
	}
	return nil
}

func modeDefault(production bool) string {
	if production {
		return IdentityModeOIDC
	}
	return IdentityModeDev
}
