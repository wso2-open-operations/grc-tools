// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package middleware

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/config"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

type contextKey string

const userInfoKey contextKey = "user-info"

// UserInfo holds the authenticated user's identity extracted from the Asgardeo JWT.
//
// Note there is no Groups field. Asgardeo authenticates users and nothing more:
// roles are assigned and enforced by this platform, in its own database, and
// are resolved per request from user_role_grant. A token's group claims — if it
// carries any — are deliberately ignored.
type UserInfo struct {
	Subject string
	Email   string
	Issuer  string // the token's verified issuer (iss)
	// UserID is the caller's internal user.id, resolved alongside their grants.
	// Zero when the caller has no platform user row yet.
	UserID int
	// ManagedAuditorIDs / ManagedAuditorUUIDs are the external auditors this
	// caller administers as an External Auditor Admin, index-aligned (same
	// auditor at the same position in both). Nil for everyone else. Read fresh
	// with the grants on every request, so revoking the admin role or removing
	// an auditor from the set applies on the caller's very next request.
	ManagedAuditorIDs   []int
	ManagedAuditorUUIDs []string
}

// Config holds JWT validation settings loaded from environment variables.
type Config struct {
	// IdPs is the set of trusted issuers. Empty when TokenValidatorEnabled is false.
	IdPs                  []config.IdPConfig
	ClockSkew             time.Duration
	TokenValidatorEnabled bool
	// PrivilegeStore maps role names to privileges. Cached and refreshed every
	// 15 minutes, because that mapping changes only on a deploy.
	// When nil, privilege checking is skipped and HasPrivilege always returns
	// true — local dev only (TokenValidatorEnabled=false); always set in production.
	PrivilegeStore *privilege.Store
	// Grants loads the caller's role grants. Read fresh on EVERY request and
	// never cached: revoking a grant must take effect on the user's next
	// request, which a TTL cache could not promise.
	Grants grant.Repository
	// TestKeyFuncs maps issuer → jwt.Keyfunc, bypassing JWKS cache construction.
	// Never set in production; used by unit tests to inject pre-built key functions.
	TestKeyFuncs map[string]jwt.Keyfunc
	// Verifier, when set, supplies the IdP key functions instead of Auth
	// building its own JWKS caches — so user auth and the portal ingress share
	// one cache. Nil falls back to the built-in per-issuer construction.
	Verifier *IdPVerifier
	// Router resolves a request to its route pattern before the mux serves it.
	// Nil skips the external-caller guard, as a nil PrivilegeStore skips
	// privilege resolution; always set in production.
	Router *http.ServeMux
	// InternalEmailDomains is the corporate-domain set a caller's email must
	// fall under to count as internal. Config rejects an empty set at startup.
	InternalEmailDomains []string
}

// idpRuntime pairs a configured IdP with its JWKS-backed key function.
type idpRuntime struct {
	cfg     config.IdPConfig
	keyFunc jwt.Keyfunc
}

// jwtClaims is deliberately minimal. A "groups" claim is not read even if the
// token carries one: role assignment moved into this platform's database, and
// continuing to read groups would leave a second, invisible source of authority.
type jwtClaims struct {
	Email string `json:"email"`
	// Raw because Asgardeo types it inconsistently; see parseEmailVerified.
	EmailVerified json.RawMessage `json:"email_verified"`
	jwt.RegisteredClaims
}

type authErrorBody struct {
	Message string `json:"message"`
}

func writeAuthError(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: message})
}

// writeGrantLoadError responds 503, not 401, when the entity is unreachable
// mid-request. A 401 is indistinguishable from a bad token and sends the user
// to re-login, which cannot help — the entity being down is an outage, not an
// auth failure, and retrying the request is the correct client behaviour.
func writeGrantLoadError(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: "Unable to verify your access right now. Please try again shortly."})
}

// writeForbidden responds 403 for an external caller off the audit surface,
// with the same message every other 403 in the app sends — it names no reason,
// so the allow-list is not described to a prober.
func writeForbidden(w http.ResponseWriter) {
	response.WriteError(w, http.StatusForbidden, response.ErrMsgForbidden)
}

// jwkEntry holds a single RSA public key extracted from a JWKS response.
type jwkEntry struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwksDoc struct {
	Keys []jwkEntry `json:"keys"`
}

// jwksCache fetches and caches RSA public keys from a JWKS endpoint.
// It reads only the n/e parameters and ignores x5c/x5t entirely, which avoids
// compatibility issues with Asgardeo's JWKS certificates (negative serial numbers,
// x5t#S256 mismatches) introduced by Go 1.23's stricter x509 validation.
type jwksCache struct {
	mu       sync.RWMutex
	keys     map[string]*rsa.PublicKey
	endpoint string
	client   *http.Client
}

func newJWKSCache(ctx context.Context, endpoint string) (*jwksCache, error) {
	c := &jwksCache{
		endpoint: endpoint,
		client:   &http.Client{Timeout: 10 * time.Second},
		keys:     make(map[string]*rsa.PublicKey),
	}
	if err := c.refresh(); err != nil {
		return nil, err
	}
	go func() {
		t := time.NewTicker(15 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if err := c.refresh(); err != nil {
					slog.Error("JWKS refresh failed", "endpoint", endpoint, "err", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return c, nil
}

func (c *jwksCache) refresh() error {
	resp, err := c.client.Get(c.endpoint)
	if err != nil {
		return fmt.Errorf("fetch JWKS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch JWKS: unexpected status %d", resp.StatusCode)
	}

	var doc jwksDoc
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return fmt.Errorf("decode JWKS: %w", err)
	}

	next := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Kid == "" || k.Kty != "RSA" || k.N == "" || k.E == "" {
			continue
		}
		pub, err := rsaPublicKeyFromJWK(k.N, k.E)
		if err != nil {
			slog.Warn("skipping JWK with invalid RSA params", "kid", k.Kid, "err", err)
			continue
		}
		next[k.Kid] = pub
	}

	c.mu.Lock()
	c.keys = next
	c.mu.Unlock()
	slog.Info("JWKS refreshed", "keys", len(next))
	return nil
}

func (c *jwksCache) lookup(kid string) (*rsa.PublicKey, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	k, ok := c.keys[kid]
	return k, ok
}

// rsaPublicKeyFromJWK reconstructs an *rsa.PublicKey from the base64url-encoded
// modulus (n) and public exponent (e) carried in a JWK. No x5c or x5t needed.
func rsaPublicKeyFromJWK(nB64, eB64 string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(nB64)
	if err != nil {
		return nil, fmt.Errorf("decode n: %w", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(eB64)
	if err != nil {
		return nil, fmt.Errorf("decode e: %w", err)
	}
	e := 0
	for _, b := range eBytes {
		e = e<<8 | int(b)
	}
	if e < 3 || e%2 == 0 {
		return nil, fmt.Errorf("invalid RSA exponent: %d", e)
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}, nil
}

// buildIdPRuntimes builds one JWKS-backed key function per trusted issuer,
// indexed by issuer so the token's iss claim selects the right IdP. An issuer
// present in testKeyFuncs skips JWKS/HTTPS entirely (unit tests only).
func buildIdPRuntimes(idpCfgs []config.IdPConfig, testKeyFuncs map[string]jwt.Keyfunc) (map[string]idpRuntime, error) {
	idps := make(map[string]idpRuntime, len(idpCfgs))
	for _, idp := range idpCfgs {
		if kf, ok := testKeyFuncs[idp.Issuer]; ok {
			idps[idp.Issuer] = idpRuntime{cfg: idp, keyFunc: kf}
			continue
		}
		u, parseErr := url.Parse(idp.JWKSEndpoint)
		if parseErr != nil || u.Scheme != "https" {
			return nil, fmt.Errorf("JWKS endpoint must use https, got: %s", idp.JWKSEndpoint)
		}
		cache, err := newJWKSCache(context.Background(), idp.JWKSEndpoint)
		if err != nil {
			return nil, fmt.Errorf("initialise JWKS from %s: %w", idp.JWKSEndpoint, err)
		}
		c := cache
		idps[idp.Issuer] = idpRuntime{
			cfg: idp,
			keyFunc: func(token *jwt.Token) (any, error) {
				kid, _ := token.Header["kid"].(string)
				key, ok := c.lookup(kid)
				if !ok {
					return nil, fmt.Errorf("key %q not found in JWKS", kid)
				}
				return key, nil
			},
		}
	}
	return idps, nil
}

// IdPVerifier holds the trusted IdPs with their JWKS-backed key functions,
// built once and shared between Auth and the portal ingress so both use the
// same JWKS cache instead of each running its own refresh loop.
type IdPVerifier struct {
	idps map[string]idpRuntime
}

// NewIdPVerifier builds an IdPVerifier from the configured IdPs. Call once at
// startup; the returned value is safe for concurrent use.
func NewIdPVerifier(idpCfgs []config.IdPConfig) (*IdPVerifier, error) {
	idps, err := buildIdPRuntimes(idpCfgs, nil)
	if err != nil {
		return nil, err
	}
	return &IdPVerifier{idps: idps}, nil
}

// NewIdPVerifierWithKeyFuncs is NewIdPVerifier with per-issuer key functions
// injected, bypassing JWKS construction. Test-only, mirroring
// Config.TestKeyFuncs.
func NewIdPVerifierWithKeyFuncs(idpCfgs []config.IdPConfig, keyFuncs map[string]jwt.Keyfunc) (*IdPVerifier, error) {
	idps, err := buildIdPRuntimes(idpCfgs, keyFuncs)
	if err != nil {
		return nil, err
	}
	return &IdPVerifier{idps: idps}, nil
}

// Auth validates the caller's JWT on every request and stores the resulting
// UserInfo in the context. The token is read from Choreo's gateway-forwarded
// X-Jwt-Assertion header when present, falling back to a raw Authorization:
// Bearer header for callers that reach the backend without going through the
// gateway (local dev, direct pod access). Either source is verified the same
// way — full RS256 signature check against the matching IdP's JWKS — so which
// header carried the token has no bearing on trust.
// When TokenValidatorEnabled is false the token is only decoded without signature
// verification — for local development only.
func Auth(cfg Config) func(http.Handler) http.Handler {
	var idps map[string]idpRuntime
	switch {
	case cfg.Verifier != nil:
		idps = cfg.Verifier.idps
	case cfg.TokenValidatorEnabled:
		built, err := buildIdPRuntimes(cfg.IdPs, cfg.TestKeyFuncs)
		if err != nil {
			panic("auth: " + err.Error())
		}
		idps = built
	default:
		idps = make(map[string]idpRuntime)
	}

	// An unverified token's email claim proves nothing, so the guard is skipped
	// in local dev alongside signature and privilege checks.
	guard := callerGuard{
		router:  cfg.Router,
		domains: internalDomainSet(cfg.InternalEmailDomains),
		enabled: cfg.TokenValidatorEnabled && cfg.Router != nil,
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/health" {
				next.ServeHTTP(w, r)
				return
			}

			tokenStr := requestToken(r)
			if tokenStr == "" {
				writeAuthError(w, "You are not authorized to perform this action. Please try again.")
				return
			}

			info, verified, err := extractUserInfo(tokenStr, cfg, idps)
			if err != nil {
				slog.ErrorContext(r.Context(), "auth: token validation failed", "err", err)
				writeAuthError(w, "You are not authorized to perform this action. Please try again.")
				return
			}

			// Second fence: confine an external caller to the audit surface
			// before any handler runs, so a route missing its privilege check
			// is still unreachable.
			internal, blocked := guard.evaluate(r, info.Email, verified)
			if blocked {
				writeForbidden(w)
				return
			}

			ctx := context.WithValue(r.Context(), userInfoKey, info)
			if cfg.PrivilegeStore != nil && cfg.Grants != nil {
				// Fail closed on a grant-load failure. With no grants the
				// caller's authorisation is unknown, and guessing in either
				// direction is worse than a clear error: guessing "none" looks
				// to the user like their access was revoked, and guessing
				// "previous" would need a cache this deliberately does not have.
				caller, gErr := cfg.Grants.ForUUID(r.Context(), info.Subject)
				if gErr != nil {
					slog.ErrorContext(r.Context(), "auth: failed to load grants", "err", gErr)
					writeGrantLoadError(w)
					return
				}
				info.UserID = caller.UserID
				for _, m := range caller.ManagedAuditors {
					info.ManagedAuditorIDs = append(info.ManagedAuditorIDs, m.ID)
					info.ManagedAuditorUUIDs = append(info.ManagedAuditorUUIDs, m.UUID)
				}
				// Log-only for a mismatch that only narrows access on its own.
				// Corrected for the one direction where believing the token
				// would grant more access than the row intends: an EXTERNAL
				// row must never ride a domain-internal classification onto
				// the internal surface.
				if guard.enabled && caller.UserType != "" {
					wantInternal := caller.UserType != externalUserType
					if wantInternal != internal {
						slog.WarnContext(r.Context(), "auth: caller classification disagrees with user_type",
							"internalCaller", internal,
							"userType", caller.UserType)
						if internal && !wantInternal {
							internal = false
							if _, visible := guard.externallyVisible(r); !visible {
								writeForbidden(w)
								return
							}
						}
					}
				}
				set := grant.Resolve(caller.Grants, cfg.PrivilegeStore)
				ctx = context.WithValue(ctx, userInfoKey, info)
				ctx = grant.WithContext(ctx, set)
				// The union is also published under the privilege key so the
				// Audit Hub's existing unscoped checks keep working unchanged
				// while it migrates. Risk-side code should ask the grant Set,
				// which can answer per-scope.
				ctx = privilege.WithContext(ctx, set.PrivilegeMap())
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// UserInfoFromContext retrieves the authenticated user from the context.
// Returns nil if the auth middleware was not applied.
func UserInfoFromContext(ctx context.Context) *UserInfo {
	v, _ := ctx.Value(userInfoKey).(*UserInfo)
	return v
}

// WithUserInfo injects a UserInfo into the context (test helper).
func WithUserInfo(ctx context.Context, user *UserInfo) context.Context {
	return context.WithValue(ctx, userInfoKey, user)
}

// requestToken returns the caller's token string, preferring Choreo's
// gateway-forwarded X-Jwt-Assertion header over a raw Authorization: Bearer
// header. Both are handed to the same signature-verified extraction path —
// this only selects which header the string came from, not how much it's
// trusted.
func requestToken(r *http.Request) string {
	if assertion := r.Header.Get("X-Jwt-Assertion"); assertion != "" {
		return assertion
	}
	v := r.Header.Get("Authorization")
	after, ok := strings.CutPrefix(v, "Bearer ")
	if !ok {
		return ""
	}
	return after
}

// extractUserInfo validates the token and returns the caller's identity. In
// production it selects the IdP by the token's iss claim: an unknown issuer is
// rejected with the same generic error as any other invalid token, so the set of
// configured issuers is not leaked.
//
// The email_verified verdict is returned alongside rather than put on UserInfo:
// nothing downstream should re-decide who is internal.
func extractUserInfo(tokenStr string, cfg Config, idps map[string]idpRuntime) (*UserInfo, emailVerification, error) {
	if !cfg.TokenValidatorEnabled {
		// Local dev: decode without signature verification. No IdP selection.
		var c jwtClaims
		if _, _, err := new(jwt.Parser).ParseUnverified(tokenStr, &c); err != nil {
			return nil, emailVerificationAbsent, fmt.Errorf("decode token: %w", err)
		}
		sub, err := c.GetSubject()
		if err != nil || sub == "" {
			return nil, emailVerificationAbsent, fmt.Errorf("token missing sub claim")
		}
		return &UserInfo{Subject: sub, Email: c.Email, Issuer: c.Issuer}, parseEmailVerified(c.EmailVerified), nil
	}

	// Read the issuer from the unverified token only to pick the IdP; nothing else
	// from this parse is trusted.
	var probe jwtClaims
	if _, _, err := new(jwt.Parser).ParseUnverified(tokenStr, &probe); err != nil {
		return nil, emailVerificationAbsent, fmt.Errorf("decode token: %w", err)
	}
	rt, ok := idps[probe.Issuer]
	if !ok {
		return nil, emailVerificationAbsent, fmt.Errorf("unknown issuer")
	}

	// Fail closed on an IdP with no audiences. jwt.WithAudience DISABLES the aud
	// check entirely when handed an empty slice ("Supplying an empty slice will
	// disable aud checking" — validator.go), so without this a misconfigured IdP
	// would accept a token minted for any application sharing the issuer. Config
	// already refuses to boot in that state; this is the second fence, because
	// the failure mode is silent acceptance rather than a visible error.
	if len(rt.cfg.Audiences) == 0 {
		return nil, emailVerificationAbsent, fmt.Errorf("idp %q has no configured audience", probe.Issuer)
	}

	var c jwtClaims
	token, err := jwt.ParseWithClaims(tokenStr, &c, rt.keyFunc,
		jwt.WithIssuer(rt.cfg.Issuer),
		// Any-of: the token's `aud` must match one configured audience. More
		// than one frontend application can front this backend, and each mints
		// tokens carrying its own client ID.
		jwt.WithAudience(rt.cfg.Audiences...),
		jwt.WithLeeway(cfg.ClockSkew),
		jwt.WithExpirationRequired(),
		jwt.WithValidMethods([]string{"RS256"}),
	)
	if err != nil {
		return nil, emailVerificationAbsent, fmt.Errorf("validate token: %w", err)
	}
	if !token.Valid {
		return nil, emailVerificationAbsent, fmt.Errorf("invalid token")
	}

	sub, err := c.GetSubject()
	if err != nil || sub == "" {
		return nil, emailVerificationAbsent, fmt.Errorf("token missing sub claim")
	}

	return &UserInfo{
		Subject: sub,
		Email:   c.Email,
		Issuer:  rt.cfg.Issuer,
	}, parseEmailVerified(c.EmailVerified), nil
}
