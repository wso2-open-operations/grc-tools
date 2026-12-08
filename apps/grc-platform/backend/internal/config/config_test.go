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

package config

import (
	"net"
	"slices"
	"strings"
	"testing"
)

// setRequiredNonAuthEnv sets every mustEnv-required variable Load() needs
// besides the Asgardeo JWT ones, so these tests can isolate the
// AUTH_TOKEN_VALIDATOR_ENABLED/APP_ENV guard without also exercising the rest
// of Load()'s required-env surface.
func setRequiredNonAuthEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"COMPLIANCE_ENTITY_BASE_URL": "http://localhost:8080",
		"HR_ENTITY_GRAPHQL_URL":      "http://localhost:8091/graphql",
		"HR_ENTITY_TOKEN_URL":        "http://localhost:8091/token",
		"HR_ENTITY_CLIENT_ID":        "id",
		"HR_ENTITY_CLIENT_SECRET":    "secret",
		"EMAIL_SERVICE_URL":          "http://localhost:8092",
		"EMAIL_FROM_ADDRESS":         "noreply@example.com",
		"FRONTEND_BASE_URL":          "http://localhost:3000",
		"ONE_WSO2_WEBAPP_URL":        "http://localhost:3001",
		"EMAIL_CLIENT_ID":            "id",
		"EMAIL_CLIENT_SECRET":        "secret",
		"EMAIL_TOKEN_URL":            "http://localhost:8092/token",
	} {
		t.Setenv(k, v)
	}
}

// TestLoadRefusesTokenValidatorDisabledWithoutLocalAppEnv is the regression
// test for the kill-switch finding: AUTH_TOKEN_VALIDATOR_ENABLED=false
// disables both signature verification and every privilege check
// (allow-all — see HasPrivilege). A single misconfigured env var in a real
// deployment would be a silent, total auth bypass, so Load() must refuse to
// start unless APP_ENV=local also confirms this is a developer's machine.
func TestLoadRefusesTokenValidatorDisabledWithoutLocalAppEnv(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() with AUTH_TOKEN_VALIDATOR_ENABLED=false and no APP_ENV = nil error, want a refusal to start")
	}
	if !strings.Contains(err.Error(), "APP_ENV=local") {
		t.Fatalf("Load() error = %q, want it to mention APP_ENV=local", err.Error())
	}
}

// TestLoadRefusesTokenValidatorDisabledWithWrongAppEnv guards against a
// misconfigured deployment carrying some other APP_ENV value (e.g.
// "staging", "production") and satisfying a naive non-empty check.
func TestLoadRefusesTokenValidatorDisabledWithWrongAppEnv(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "staging")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() with AUTH_TOKEN_VALIDATOR_ENABLED=false and APP_ENV=staging = nil error, want a refusal to start")
	}
}

// TestLoadAllowsTokenValidatorDisabledWithLocalAppEnv confirms the intended
// local-dev path still works: APP_ENV=local permits the bypass.
func TestLoadAllowsTokenValidatorDisabledWithLocalAppEnv(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() with AUTH_TOKEN_VALIDATOR_ENABLED=false and APP_ENV=local = error %v, want success", err)
	}
	if cfg.Auth.TokenValidatorEnabled {
		t.Fatal("cfg.Auth.TokenValidatorEnabled = true, want false")
	}
}

// TestLoadDefaultTokenValidatorEnabledIgnoresAppEnv confirms the guard only
// applies when the validator is actually disabled — an unset
// AUTH_TOKEN_VALIDATOR_ENABLED (secure default) must boot with no APP_ENV at
// all, the normal shape of a real deployment.
func TestLoadDefaultTokenValidatorEnabledIgnoresAppEnv(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("AUTH_JWKS_ENDPOINT", "https://example.asgardeo.io/jwks")
	t.Setenv("AUTH_ISSUER", "https://example.asgardeo.io")
	t.Setenv("AUTH_AUDIENCE", "aud")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() with AUTH_TOKEN_VALIDATOR_ENABLED unset and no APP_ENV = error %v, want success", err)
	}
	if !cfg.Auth.TokenValidatorEnabled {
		t.Fatal("cfg.Auth.TokenValidatorEnabled = false, want true (secure default)")
	}
}

// Lead-escalation emails reach people outside the risk/audit itself, so only
// the two exact spellings may override the built-in default — a typo must leave
// it alone rather than resolve to "on". Replaces AUDIT_LEAD_ESCALATION_ENABLED.
func TestLeadEscalationEmailsOverride(t *testing.T) {
	tests := []struct {
		name string
		env  string // always set (possibly to ""), so an ambient value can't leak in
		want bool
	}{
		{"unset/empty uses the code default", "", LeadEscalationEmailsDefault},
		{"true enables", "true", true},
		{"false disables", "false", false},
		{"typo uses the code default", "ture", LeadEscalationEmailsDefault},
		{"TRUE is not true", "TRUE", LeadEscalationEmailsDefault},
		{"1 is not true", "1", LeadEscalationEmailsDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LEAD_ESCALATION_EMAILS_ENABLED", tt.env)
			if got := leadEscalationEmailsEnabled(); got != tt.want {
				t.Errorf("leadEscalationEmailsEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Guards the shipped default. Flipping it is a deliberate release decision, so
// this failing is the reminder to update the docs and each environment's
// override.
func TestLeadEscalationEmailsDefaultIsOff(t *testing.T) {
	if LeadEscalationEmailsDefault {
		t.Error("lead-escalation emails ship enabled — intended? update the design docs and .env.example")
	}
}

// EMAIL_NOTIFICATIONS_ENABLED is the master mute for both modules, so only the
// two exact spellings override the default; a typo must not silence every
// notification.
func TestEmailNotificationsOverride(t *testing.T) {
	tests := []struct {
		name string
		env  string // always set (possibly to ""), so an ambient value can't leak in
		want bool
	}{
		{"unset/empty uses the code default", "", EmailNotificationsDefault},
		{"true enables", "true", true},
		{"false disables", "false", false},
		{"typo uses the code default", "flase", EmailNotificationsDefault},
		{"FALSE is not false", "FALSE", EmailNotificationsDefault},
		{"0 is not false", "0", EmailNotificationsDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("EMAIL_NOTIFICATIONS_ENABLED", tt.env)
			if got := emailNotificationsEnabled(); got != tt.want {
				t.Errorf("emailNotificationsEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Guards the shipped default: email is the platform's only notification
// channel, so it must be on unless an operator explicitly mutes it.
func TestEmailNotificationsDefaultIsOn(t *testing.T) {
	if !EmailNotificationsDefault {
		t.Error("email notifications ship disabled — intended? no module would send any email")
	}
}

// With the master switch off, the five EMAIL_* service vars are relaxed from
// mustEnv to optional so "run with no email" is a first-class local/CI mode;
// with it on (the default) they stay required.
func TestLoadEmailVarsRequiredUnlessDisabled(t *testing.T) {
	setAuthEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
		t.Setenv("APP_ENV", "local")
	}

	// Explicitly blank the five EMAIL_* so an ambient value (a dev who ran
	// `source .env` before `go test`) can't make the "unset" cases pass or
	// fail for the wrong reason — mustEnv treats "" as missing.
	clearEmailEnv := func(t *testing.T) {
		t.Helper()
		for _, k := range []string{
			"EMAIL_SERVICE_URL", "EMAIL_FROM_ADDRESS", "EMAIL_CLIENT_ID",
			"EMAIL_CLIENT_SECRET", "EMAIL_TOKEN_URL",
		} {
			t.Setenv(k, "")
		}
	}

	t.Run("missing EMAIL_* fails when notifications enabled", func(t *testing.T) {
		setAuthEnv(t)
		clearEmailEnv(t)
		t.Setenv("EMAIL_NOTIFICATIONS_ENABLED", "true") // explicit, not ambient
		for _, k := range []string{
			"COMPLIANCE_ENTITY_BASE_URL", "HR_ENTITY_GRAPHQL_URL", "HR_ENTITY_TOKEN_URL",
			"HR_ENTITY_CLIENT_ID", "HR_ENTITY_CLIENT_SECRET",
		} {
			t.Setenv(k, "x")
		}
		// Not "x" like the rest: Load insists both of these are real origins.
		t.Setenv("FRONTEND_BASE_URL", "https://grc.example.com")
		t.Setenv("ONE_WSO2_WEBAPP_URL", "https://one.example.com")
		if _, err := Load(); err == nil {
			t.Fatal("Load() with EMAIL_* unset and notifications enabled = nil error, want failure")
		}
	})

	t.Run("missing EMAIL_* is fine when notifications disabled", func(t *testing.T) {
		setAuthEnv(t)
		clearEmailEnv(t)
		t.Setenv("EMAIL_NOTIFICATIONS_ENABLED", "false")
		for _, k := range []string{
			"COMPLIANCE_ENTITY_BASE_URL", "HR_ENTITY_GRAPHQL_URL", "HR_ENTITY_TOKEN_URL",
			"HR_ENTITY_CLIENT_ID", "HR_ENTITY_CLIENT_SECRET",
		} {
			t.Setenv(k, "x")
		}
		// Not "x" like the rest: Load insists both of these are real origins.
		t.Setenv("FRONTEND_BASE_URL", "https://grc.example.com")
		t.Setenv("ONE_WSO2_WEBAPP_URL", "https://one.example.com")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() with EMAIL_* unset and notifications disabled = %v, want success", err)
		}
		if cfg.Email.Enabled {
			t.Error("cfg.Email.Enabled = true, want false")
		}
	})
}

// SCHEDULER_ENABLED is an operational kill-switch, so — like the lead
// escalation flag — only the two exact spellings may override the built-in
// default; a typo must leave it alone rather than silently stop every sweep.
// ONE_WSO2_WEBAPP_URL builds every risk email link, so a deployment missing it
// must fail at startup rather than boot and send links nowhere.
func TestLoadRequiresOneWSO2WebappURL(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("ONE_WSO2_WEBAPP_URL", "")

	if _, err := Load(); err == nil {
		t.Fatal("Load() with ONE_WSO2_WEBAPP_URL unset = nil error, want failure")
	}
}

// ONE_WSO2_WEBAPP_URL must be a bare origin. mustEnv alone accepts whitespace
// (which normalizes to "", making every risk link relative and dead in a mail
// client) and accepts an origin that already carries /security (which doubles
// the path into a 404), so Load rejects both rather than sending bad links.
func TestLoadRejectsNonOriginOneWSO2WebappURL(t *testing.T) {
	for _, tt := range []struct{ name, value string }{
		{"whitespace only", "   "},
		{"already carries the /security path", "https://one.example.com/security"},
		{"any other path", "https://one.example.com/foo"},
		{"no scheme", "one.example.com"},
		{"scheme only", "https://"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredNonAuthEnv(t)
			setValidAuthEnv(t)
			t.Setenv("ONE_WSO2_WEBAPP_URL", tt.value)

			if _, err := Load(); err == nil {
				t.Fatalf("Load() with ONE_WSO2_WEBAPP_URL=%q = nil error, want failure", tt.value)
			}
		})
	}
}

// FRONTEND_BASE_URL is both the audit email base and the CORS-allowed origin,
// so it gets the same origin check. A trailing slash here would produce an
// Access-Control-Allow-Origin that matches no browser Origin at all.
func TestLoadRejectsNonOriginFrontendBaseURL(t *testing.T) {
	for _, tt := range []struct{ name, value string }{
		{"whitespace only", "   "},
		{"carries a path", "https://grc.example.com/grc"},
		{"no scheme", "grc.example.com"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredNonAuthEnv(t)
			setValidAuthEnv(t)
			t.Setenv("FRONTEND_BASE_URL", tt.value)

			if _, err := Load(); err == nil {
				t.Fatalf("Load() with FRONTEND_BASE_URL=%q = nil error, want failure", tt.value)
			}
		})
	}
}

// A trailing slash is cleaned rather than rejected: it is the common
// deployment typo, and the trimmed value is unambiguous.
func TestLoadNormalisesFrontendBaseURL(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("FRONTEND_BASE_URL", " https://grc.example.com/ ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if got, want := cfg.CORSAllowedOrigin, "https://grc.example.com"; got != want {
		t.Errorf("cfg.CORSAllowedOrigin = %q, want %q", got, want)
	}
	if got, want := cfg.Email.FrontendBaseURL, "https://grc.example.com"; got != want {
		t.Errorf("cfg.Email.FrontendBaseURL = %q, want %q", got, want)
	}
}

func TestLoadNormalisesOneWSO2WebappURL(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("ONE_WSO2_WEBAPP_URL", " https://one.example.com/ ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if got, want := cfg.Email.OneWSO2WebappURL, "https://one.example.com"; got != want {
		t.Errorf("cfg.Email.OneWSO2WebappURL = %q, want %q", got, want)
	}
}

func TestSchedulerEnabledOverride(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want bool
	}{
		{"empty (as good as unset) uses the code default", "", SchedulerEnabledDefault},
		{"true enables", "true", true},
		{"false disables", "false", false},
		{"typo uses the code default", "flase", SchedulerEnabledDefault},
		{"FALSE is not false", "FALSE", SchedulerEnabledDefault},
		{"0 is not false", "0", SchedulerEnabledDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set it on every row — including the empty default case — so a
			// SCHEDULER_ENABLED already in the process env (CI, a sourced
			// .env) can't decide the outcome. os.Getenv can't tell unset from
			// empty, so "" exercises the same default path as unset.
			t.Setenv("SCHEDULER_ENABLED", tt.env)
			if got := schedulerEnabled(); got != tt.want {
				t.Errorf("schedulerEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Guards the shipped default: the daily sweeps run unless an operator
// explicitly opts out.
func TestSchedulerEnabledDefaultIsOn(t *testing.T) {
	if !SchedulerEnabledDefault {
		t.Error("the background scheduler ships disabled — intended? overdue-risk escalation and audit reminders will not run automatically")
	}
}

// TestListenAddr covers the PORT format change: listenAddr must supply the
// colon net.Listen requires, and leave an already-prefixed value alone so an
// environment still holding the old ":8081" keeps booting.
func TestListenAddr(t *testing.T) {
	for _, tt := range []struct {
		name string
		port string
		want string
	}{
		{"bare port gains a colon", "8081", ":8081"},
		{"legacy colon-prefixed value is unchanged", ":8081", ":8081"},
		{"explicit host:port is unchanged", "0.0.0.0:8081", "0.0.0.0:8081"},
		{"surrounding whitespace is trimmed", " 8081 ", ":8081"},
		{"whitespace around a colon form is trimmed", " :8081", ":8081"},
		// net.Listen reads ":" as "any free port", so these must not reach it:
		// the process would start clean on a random port nothing can reach.
		{"blank falls back to the default", "", ":" + DefaultPort},
		{"whitespace-only falls back to the default", "   ", ":" + DefaultPort},
		{"a lone colon falls back to the default", " : ", ":" + DefaultPort},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := listenAddr(tt.port); got != tt.want {
				t.Errorf("listenAddr(%q) = %q, want %q", tt.port, got, tt.want)
			}
		})
	}
}

// TestLoadPortDefaultIsListenable guards the default end-to-end: it is bare, so
// without listenAddr an unset PORT would fail at net.Listen.
func TestLoadPortDefaultIsListenable(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")
	t.Setenv("PORT", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if cfg.Port != ":8081" {
		t.Errorf("cfg.Port = %q, want %q", cfg.Port, ":8081")
	}
}

// TestLoadBlankPortDoesNotBindRandomly is the regression test for a
// whitespace-only PORT. envOrDefault only substitutes on unset/empty, so " "
// used to survive as a non-empty value, trim to "", and produce ":" — which
// net.Listen accepts as "any free port".
func TestLoadBlankPortDoesNotBindRandomly(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")
	t.Setenv("PORT", "   ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if cfg.Port == ":" {
		t.Fatal(`cfg.Port = ":" — net.Listen would bind a random port`)
	}
	if want := ":" + DefaultPort; cfg.Port != want {
		t.Errorf("cfg.Port = %q, want %q", cfg.Port, want)
	}

	// The property that matters is that a concrete port is named. Asserting it
	// by binding would skip whenever 8081 is busy — i.e. whenever a dev server
	// is up, which is exactly when this runs. SplitHostPort reports an empty
	// port for ":", the wildcard net.Listen turns into a random one.
	if _, port, err := net.SplitHostPort(cfg.Port); err != nil || port == "" {
		t.Errorf("net.SplitHostPort(%q) = port %q, err %v; want a concrete port", cfg.Port, port, err)
	}
}

// TestSCIMTokenURL covers the derivation that replaced
// SCIM_INTERNAL_TOKEN_URL / SCIM_EXTERNAL_TOKEN_URL. The empty cases matter:
// a URL built from a missing org would point at /t//oauth2/token.
func TestSCIMTokenURL(t *testing.T) {
	for _, tt := range []struct {
		name    string
		baseURL string
		org     string
		want    string
	}{
		{
			name:    "derives the Asgardeo tenant token endpoint",
			baseURL: "https://api.asgardeo.io",
			org:     "wso2",
			want:    "https://api.asgardeo.io/t/wso2/oauth2/token",
		},
		{
			// Load strips the slash once, so this and scim.Client (which
			// concatenates BaseURL raw) cannot disagree about the path.
			name:    "does not normalise — that is Load's job",
			baseURL: "https://api.asgardeo.io/",
			org:     "wso2",
			want:    "https://api.asgardeo.io//t/wso2/oauth2/token",
		},
		{"empty base URL yields empty", "", "wso2", ""},
		{"empty org yields empty", "https://api.asgardeo.io", "", ""},
		{"both empty yields empty", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := SCIMTokenURL(tt.baseURL, tt.org); got != tt.want {
				t.Errorf("SCIMTokenURL(%q, %q) = %q, want %q", tt.baseURL, tt.org, got, tt.want)
			}
		})
	}
}

// TestLoadDerivesSCIMTokenURLs is the drift regression test: a token URL can
// no longer point at a different tenant than the org beside it, and a stale
// SCIM_INTERNAL_TOKEN_URL left in a deployed environment must not win.
func TestLoadDerivesSCIMTokenURLs(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")
	t.Setenv("SCIM_BASE_URL", "https://api.asgardeo.io")
	t.Setenv("SCIM_INTERNAL_ORG", "wso2")
	t.Setenv("SCIM_EXTERNAL_ORG", "wso2external")
	t.Setenv("SCIM_INTERNAL_TOKEN_URL", "https://api.asgardeo.io/t/some-other-org/oauth2/token")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if want := "https://api.asgardeo.io/t/wso2/oauth2/token"; cfg.SCIM.TokenURL != want {
		t.Errorf("cfg.SCIM.TokenURL = %q, want %q (a stale SCIM_INTERNAL_TOKEN_URL must not win)", cfg.SCIM.TokenURL, want)
	}
	if want := "https://api.asgardeo.io/t/wso2external/oauth2/token"; cfg.SCIM.ExternalTokenURL != want {
		t.Errorf("cfg.SCIM.ExternalTokenURL = %q, want %q", cfg.SCIM.ExternalTokenURL, want)
	}
}

// TestLoadSCIMUnconfiguredWithoutOrg pins the degrade-rather-than-break
// contract: with no org, directory lookups go quiet rather than fail startup.
func TestLoadSCIMUnconfiguredWithoutOrg(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")
	t.Setenv("SCIM_BASE_URL", "https://api.asgardeo.io")
	t.Setenv("SCIM_INTERNAL_ORG", "")
	t.Setenv("SCIM_EXTERNAL_ORG", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if cfg.SCIM.TokenURL != "" {
		t.Errorf("cfg.SCIM.TokenURL = %q, want empty when the org is unset", cfg.SCIM.TokenURL)
	}
	if cfg.SCIM.Configured() {
		t.Error("cfg.SCIM.Configured() = true with no org, want false")
	}
	if cfg.SCIM.ExternalConfigured() {
		t.Error("cfg.SCIM.ExternalConfigured() = true with no org, want false")
	}
}

// TestLoadNormalisesSCIMBaseURL guards a trailing slash on SCIM_BASE_URL. It
// must be normalised on the value itself, not inside SCIMTokenURL, because
// scim.Client concatenates cfg.SCIM.BaseURL raw — trimming in the helper alone
// would leave the token URL clean while every search hit a doubled "//t/..."
// path, a half-working config that is harder to diagnose than an outright one.
func TestLoadNormalisesSCIMBaseURL(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")
	t.Setenv("SCIM_BASE_URL", "  https://api.asgardeo.io/  ")
	t.Setenv("SCIM_INTERNAL_ORG", "wso2")
	t.Setenv("SCIM_EXTERNAL_ORG", "wso2external")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if want := "https://api.asgardeo.io"; cfg.SCIM.BaseURL != want {
		t.Errorf("cfg.SCIM.BaseURL = %q, want %q", cfg.SCIM.BaseURL, want)
	}
	// Spelled out the way client.go builds it, so this fails if they drift.
	if got, want := cfg.SCIM.BaseURL+"/t/"+cfg.SCIM.Org+"/scim2/Users/.search",
		"https://api.asgardeo.io/t/wso2/scim2/Users/.search"; got != want {
		t.Errorf("scim search URL = %q, want %q", got, want)
	}
	if want := "https://api.asgardeo.io/t/wso2/oauth2/token"; cfg.SCIM.TokenURL != want {
		t.Errorf("cfg.SCIM.TokenURL = %q, want %q", cfg.SCIM.TokenURL, want)
	}
}

// TestLoadSCIMConfiguredWithoutTokenURLVar pins a deliberate behaviour change:
// base URL + org + credentials is now "configured" with no token-URL variable
// set. Such an environment previously ran with no directory at all — every user
// "unknown" — from one forgotten URL. It now starts making live Asgardeo calls
// on its next deploy, so that is pinned here rather than discovered.
func TestLoadSCIMConfiguredWithoutTokenURLVar(t *testing.T) {
	setRequiredNonAuthEnv(t)
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "false")
	t.Setenv("APP_ENV", "local")
	t.Setenv("SCIM_BASE_URL", "https://api.asgardeo.io")
	t.Setenv("SCIM_INTERNAL_ORG", "wso2")
	t.Setenv("SCIM_INTERNAL_CLIENT_ID", "id")
	t.Setenv("SCIM_INTERNAL_CLIENT_SECRET", "secret")
	t.Setenv("SCIM_EXTERNAL_ORG", "wso2external")
	t.Setenv("SCIM_EXTERNAL_CLIENT_ID", "id")
	t.Setenv("SCIM_EXTERNAL_CLIENT_SECRET", "secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if !cfg.SCIM.Configured() {
		t.Error("cfg.SCIM.Configured() = false, want true — credentials alone now suffice")
	}
	if !cfg.SCIM.ExternalConfigured() {
		t.Error("cfg.SCIM.ExternalConfigured() = false, want true")
	}
}

// TestNormalizeBaseURL pins the ordering, which is the whole subtlety: trimming
// the slash first is a no-op on " https://host/ " because the string ends in a
// space, leaving both. The cmd/backfill-* tools share this function precisely
// so they cannot drift from Load on it.
func TestNormalizeBaseURL(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"already clean", "https://api.asgardeo.io", "https://api.asgardeo.io"},
		{"trailing slash", "https://api.asgardeo.io/", "https://api.asgardeo.io"},
		{"surrounding whitespace", "  https://api.asgardeo.io  ", "https://api.asgardeo.io"},
		{"whitespace outside a trailing slash", " https://api.asgardeo.io/ ", "https://api.asgardeo.io"},
		{"empty stays empty", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeBaseURL(tt.in); got != tt.want {
				t.Errorf("NormalizeBaseURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// setValidAuthEnv sets the four AUTH_* vars a full-validator boot needs.
func setValidAuthEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AUTH_TOKEN_VALIDATOR_ENABLED", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("AUTH_JWKS_ENDPOINT", "https://example.asgardeo.io/jwks")
	t.Setenv("AUTH_ISSUER", "https://example.asgardeo.io")
	t.Setenv("AUTH_AUDIENCE", "webapp-aud")
}

func TestLoadPortalConfigValidPair(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("PORTAL_AUTH_AUDIENCE", "portal-aud")
	t.Setenv("PORTAL_CLIENTS", "portal-aud:7, other-client:3")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if !cfg.PortalEnabled() {
		t.Fatal("PortalEnabled() = false, want true")
	}
	if cfg.Portal.Clients["portal-aud"] != 7 || cfg.Portal.Clients["other-client"] != 3 {
		t.Fatalf("clients not parsed: %+v", cfg.Portal.Clients)
	}
}

func TestLoadPortalConfigAudienceCollisionRefusesBoot(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("PORTAL_AUTH_AUDIENCE", "webapp-aud") // == AUTH_AUDIENCE
	t.Setenv("PORTAL_CLIENTS", "webapp-aud:7")

	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil, want error on PORTAL_AUTH_AUDIENCE == AUTH_AUDIENCE")
	}
}

func TestLoadPortalConfigHalfConfiguredRefusesBoot(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("PORTAL_AUTH_AUDIENCE", "portal-aud")
	t.Setenv("PORTAL_CLIENTS", "")

	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil, want error when only PORTAL_AUTH_AUDIENCE is set")
	}
}

func TestLoadPortalConfigMalformedClientsRefusesBoot(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("PORTAL_AUTH_AUDIENCE", "portal-aud")
	t.Setenv("PORTAL_CLIENTS", "no-colon-here")

	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil, want error on a PORTAL_CLIENTS entry with no ':'")
	}
}

func TestLoadPortalConfigNonNumericTeamIDRefusesBoot(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("PORTAL_AUTH_AUDIENCE", "portal-aud")
	t.Setenv("PORTAL_CLIENTS", "portal-aud:SRE Team")

	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil, want error on a PORTAL_CLIENTS team id that is not numeric")
	}
}

func TestLoadPortalConfigRepeatedClientIDRefusesBoot(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("PORTAL_AUTH_AUDIENCE", "portal-aud")
	t.Setenv("PORTAL_CLIENTS", "acme:7,acme:3")

	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil, want error on a PORTAL_CLIENTS entry repeating a client_id with a different team")
	}
}

// ── AUTH_AUDIENCE as a set ─────────────────────────────────────────────────────

// A second frontend application fronting this backend mints tokens carrying its
// own client ID as `aud`. Both client IDs must be accepted, and applications in
// the same Asgardeo org share an issuer, so the audience list is the only thing
// that can distinguish them.
func TestLoadAuthAudienceAcceptsCommaSeparatedList(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("AUTH_AUDIENCE", "webapp-aud, second-app-aud")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	got := cfg.Auth.IdPs[0].Audiences
	want := []string{"webapp-aud", "second-app-aud"}
	if !slices.Equal(got, want) {
		t.Fatalf("Audiences = %v, want %v (surrounding spaces trimmed)", got, want)
	}
}

// The single-value case is the one every current deployment is in.
func TestLoadAuthAudienceSingleValueYieldsOneEntry(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if got := cfg.Auth.IdPs[0].Audiences; !slices.Equal(got, []string{"webapp-aud"}) {
		t.Fatalf("Audiences = %v, want [webapp-aud]", got)
	}
}

// A stray comma must not silently add "" to the accepted set: an empty audience
// would authenticate a token carrying none. Fail at boot instead.
func TestLoadAuthAudienceStrayCommaRefusesBoot(t *testing.T) {
	for _, raw := range []string{"webapp-aud,", ",webapp-aud", "webapp-aud,,other"} {
		t.Run(raw, func(t *testing.T) {
			setRequiredNonAuthEnv(t)
			setValidAuthEnv(t)
			t.Setenv("AUTH_AUDIENCE", raw)

			if _, err := Load(); err == nil {
				t.Fatalf("Load() = nil for AUTH_AUDIENCE=%q, want error on the empty entry", raw)
			}
		})
	}
}

// The portal audience is the ONLY thing separating a machine token from a user
// token — same issuer, same keys. Adding a second user audience must not be able
// to re-open that by colliding with it on any entry but the first.
func TestLoadPortalAudienceCollisionOnSecondEntryRefusesBoot(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("AUTH_AUDIENCE", "webapp-aud,portal-aud")
	t.Setenv("PORTAL_AUTH_AUDIENCE", "portal-aud")
	t.Setenv("PORTAL_CLIENTS", "portal-aud:7")

	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil, want error when PORTAL_AUTH_AUDIENCE collides with a non-first AUTH_AUDIENCE entry")
	}
}

func TestLoadAuthAudienceDeduplicates(t *testing.T) {
	setRequiredNonAuthEnv(t)
	setValidAuthEnv(t)
	t.Setenv("AUTH_AUDIENCE", "webapp-aud,webapp-aud")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if got := cfg.Auth.IdPs[0].Audiences; !slices.Equal(got, []string{"webapp-aud"}) {
		t.Fatalf("Audiences = %v, want [webapp-aud]", got)
	}
}

// Completing a review emails a report to many people and cannot be undone, so
// only the two exact spellings may override the built-in default — a typo must
// leave it OFF rather than resolve to "on".
func TestRiskReviewCompletionOverride(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want bool
	}{
		{"unset/empty uses the code default", "", RiskReviewCompletionDefault},
		{"true enables", "true", true},
		{"false disables", "false", false},
		{"typo uses the code default", "ture", RiskReviewCompletionDefault},
		{"TRUE is not true", "TRUE", RiskReviewCompletionDefault},
		{"1 is not true", "1", RiskReviewCompletionDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("RISK_REVIEW_COMPLETION_ENABLED", tt.env)
			if got := riskReviewCompletionEnabled(); got != tt.want {
				t.Errorf("riskReviewCompletionEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Guards the shipped default: switching the feature on is a deliberate release
// decision, so this failing is the reminder to update the docs and each
// environment's override.
func TestRiskReviewCompletionDefaultIsOff(t *testing.T) {
	if RiskReviewCompletionDefault {
		t.Fatal("RiskReviewCompletionDefault must ship off")
	}
}
