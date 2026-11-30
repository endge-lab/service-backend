package auth

import (
	"context"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/endge-lab/service-backend/internal/config"
	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/golang-jwt/jwt/v5"
)

type Claims struct {
	ProviderID     string
	Subject        string
	Issuer         string
	Username       string
	DisplayName    string
	Nonce          string
	Groups         []string
	PlatformAdmin  bool
	ExpiresAt      time.Time
	IssuedAt       time.Time
	TokenHash      string
	Attributes     map[string]any
	ExternalAccess *entities.ExternalAccessSnapshot
}

type Resolver interface {
	Resolve(context.Context, string) (Claims, error)
}

type resolver struct {
	config  config.IdentityConfig
	issuers map[string]issuerVerifier
}

type issuerVerifier struct {
	config config.OIDCIssuer
	keys   keyfunc.Keyfunc
}

func NewResolver(ctx context.Context, cfg *config.Config) (Resolver, error) {
	value := &resolver{config: cfg.Identity}
	if cfg.Identity.Mode == config.IdentityModeOIDC {
		value.issuers = make(map[string]issuerVerifier)
		for _, issuer := range cfg.Identity.TrustedIssuers() {
			keys, err := keyfunc.NewDefaultCtx(ctx, []string{issuer.JWKSURL})
			if err != nil {
				return nil, fmt.Errorf("initialize OIDC JWKS for provider %q: %w", issuer.ProviderID, err)
			}
			value.issuers[issuer.Issuer] = issuerVerifier{config: issuer, keys: keys}
		}
	}
	return value, nil
}

func (r *resolver) Resolve(ctx context.Context, raw string) (Claims, error) {
	if r.config.Mode == config.IdentityModeDev {
		return Claims{ProviderID: config.IdentityModeDev, Subject: r.config.DevSubject, Issuer: "urn:endge:dev", Username: r.config.DevUsername, DisplayName: r.config.DevDisplayName, PlatformAdmin: r.config.DevPlatformAdmin}, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Claims{}, fmt.Errorf("bearer token is required")
	}

	claims := jwt.MapClaims{}
	var verifier issuerVerifier
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		// Unverified iss selects keys only from the startup allowlist.
		issuer, err := claims.GetIssuer()
		known, ok := r.issuers[issuer]
		if err != nil || !ok {
			return nil, fmt.Errorf("token issuer is not trusted")
		}
		if kid, _ := token.Header["kid"].(string); strings.TrimSpace(kid) == "" {
			return nil, fmt.Errorf("token kid is required")
		}
		verifier = known
		return verifier.keys.KeyfuncCtx(ctx)(token)
	}, jwt.WithJSONNumber(), jwt.WithValidMethods(r.config.AllowedAlgorithms), jwt.WithLeeway(30*time.Second))
	if err != nil || !token.Valid {
		return Claims{}, fmt.Errorf("invalid bearer token")
	}

	subject, err := claims.GetSubject()
	if err != nil || strings.TrimSpace(subject) == "" {
		return Claims{}, fmt.Errorf("token subject is required")
	}
	issuer, err := claims.GetIssuer()
	if err != nil || issuer != verifier.config.Issuer {
		return Claims{}, fmt.Errorf("token issuer is invalid")
	}
	audience, err := claims.GetAudience()
	if err != nil || !intersects(audience, verifier.config.AllowedAudiences) {
		return Claims{}, fmt.Errorf("token audience is invalid")
	}
	expires, err := claims.GetExpirationTime()
	if err != nil || expires == nil {
		return Claims{}, fmt.Errorf("token expiration is required")
	}

	var issuedAt time.Time
	if issued, issuedErr := claims.GetIssuedAt(); issuedErr == nil && issued != nil {
		issuedAt = issued.Time
	}
	groups := claimStrings(claims[r.config.GroupsClaim])
	return Claims{
		ProviderID: verifier.config.ProviderID, Subject: subject, Issuer: issuer,
		IssuedAt: issuedAt, TokenHash: hex.EncodeToString(hashToken(raw)), Attributes: map[string]any(claims),
		Username: claimString(claims[r.config.UsernameClaim]), DisplayName: claimString(claims[r.config.DisplayNameClaim]),
		Nonce: claimString(claims["nonce"]), Groups: groups, ExpiresAt: expires.Time,
		PlatformAdmin: slices.Contains(verifier.config.PlatformAdminSubjects, subject) || intersects(groups, verifier.config.PlatformAdminGroups),
	}, nil
}

func claimString(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

func claimStrings(value any) []string {
	switch typed := value.(type) {
	case string:
		return strings.Fields(typed)
	case []string:
		return typed
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := claimString(item); text != "" {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func intersects(left, right []string) bool {
	for _, value := range left {
		if slices.Contains(right, value) {
			return true
		}
	}
	return false
}
