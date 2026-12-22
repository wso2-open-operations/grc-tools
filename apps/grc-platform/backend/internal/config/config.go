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
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	// Port is the net.Listen address, always colon-prefixed. PORT itself is
	// written bare ("8081") to match component.yaml; listenAddr bridges them.
	Port                    string
	Auth                    AuthConfig
	ComplianceEntityBaseURL string
	HREntity                HREntityConfig
	SCIM                    SCIMConfig
	CORSAllowedOrigin       string
	AIValidation            AIValidationConfig
	AIGateway               AIGatewayConfig
	Email                   EmailConfig
	// LeadEscalationEmailsEnabled turns on emailing a person's HR line manager
	// (their "lead" — see EmailConfig's comment) when work they are responsible
	// for is escalated: an overdue audit item's owner's lead (the audit
	// reminder sweep), and a risk's assigner/action-owner leads (on
	// escalation). One switch for both modules — it replaces the old
	// AUDIT_LEAD_ESCALATION_ENABLED. See LeadEscalationEmailsDefault.
	LeadEscalationEmailsEnabled bool
	// RiskReviewCompletionEnabled turns on the quarterly risk review button
	// ("Completed the Risk Review for Qx") and its three routes. See
	// RiskReviewCompletionDefault.
	RiskReviewCompletionEnabled bool
	// AuditReminderCCEnabled copies the compliance admins on the audit
	// reminder emails to an item's assignee and lead. See AuditReminderCCDefault.
	AuditReminderCCEnabled bool
	// AuditReminderDailyEnabled makes the audit statuses waiting on the
	// compliance team or the auditor remind every day. See AuditReminderDailyDefault.
	AuditReminderDailyEnabled bool
	// AuditWorkflowRemindersEnabled switches Design controls and tracked OE
	// controls to the ultimate and individual deadline reminders.
	AuditWorkflowRemindersEnabled bool
	// SchedulerEnabled turns the background scheduler (internal/scheduler) on
	// or off. It is the single switch for every daily sweep at once — today
	// the overdue-risk escalation and the audit due-date reminder digest. See
	// SchedulerEnabledDefault.
	SchedulerEnabled bool
	// Portal configures the Evidence Portal machine-to-machine ingress
	// (/api/v1/evidence-portal/*). Zero value means the ingress does not mount.
	Portal PortalConfig
	// UserGuideURL is GRC_USER_GUIDE_URL, served back by GET
	// /api/v1/meta/user-guide-url. Optional: "" means not configured, and
	// callers (e.g. One WSO2's Security and Compliance rail) hide the row
	// rather than treating it as an error — changing or unsetting this link
	// is then just an env var edit, not a frontend redeploy.
	UserGuideURL string
	// RiskProcedureURL is GRC_RISK_PROCEDURE_URL, served back by GET
	// /api/v1/meta/risk-procedure-url. Same contract as UserGuideURL: optional,
	// "" hides the row, changing it is an env var edit.
	RiskProcedureURL string
	// ComplianceURL is GRC_COMPLIANCE_URL, served back by GET
	// /api/v1/meta/compliance-url (the SOP-Governance "Compliance" row).
	// Optional, "" hides the row. Like ComplianceCalendarURL, it is shown to
	// every internal caller, GRC grant or not.
	ComplianceURL string
	// ComplianceCalendarURL is GRC_COMPLIANCE_CALENDAR_URL, served back by GET
	// /api/v1/meta/compliance-calendar-url. Optional, "" hides the row. Like
	// ComplianceURL, it is shown to every internal caller, GRC grant or not.
	ComplianceCalendarURL string
}

// PortalConfig configures the Evidence Portal client-credentials ingress.
// Audience is the expected `aud`; Clients maps each accepted client_id (token
// `sub`) to its audit_team.id, verified to still exist at startup by cmd/server.
type PortalConfig struct {
	Audience string
	Clients  map[string]int
}

// configured reports whether both halves of the portal config are present.
// The full mount gate additionally requires a real token validator — see
// Config.PortalEnabled.
func (p PortalConfig) configured() bool {
	return p.Audience != "" && len(p.Clients) > 0
}

// PortalEnabled is the three-term mount gate: audience + clients + signature
// verification. The machine ingress is never extended the local-dev
// unverified-decode bypass, so it simply does not mount when that is on.
func (c Config) PortalEnabled() bool {
	return c.Portal.configured() && c.Auth.TokenValidatorEnabled
}

// parsePortalClients parses PORTAL_CLIENTS ("client_id:team_id[,client_id:team_id...]")
// into a client_id -> audit_team.id map. A team id is checked against the live
// team list at startup by cmd/server.resolvePortalClients, not here.
func parsePortalClients(raw string) (map[string]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	out := make(map[string]int)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		id, teamID, ok := strings.Cut(entry, ":")
		id = strings.TrimSpace(id)
		teamID = strings.TrimSpace(teamID)
		if !ok || id == "" || teamID == "" {
			return nil, fmt.Errorf("PORTAL_CLIENTS entry %q is not in client_id:team_id form", entry)
		}
		n, err := strconv.Atoi(teamID)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("PORTAL_CLIENTS entry %q: team_id must be a positive integer", entry)
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("PORTAL_CLIENTS entry %q: client_id %q is already bound to a team", entry, id)
		}
		out[id] = n
	}
	return out, nil
}

// SchedulerEnabledDefault is the built-in setting for the background
// scheduler, used by every environment that does not override it. On by
// default: the daily sweeps are core behaviour, and an operator disabling them
// is the exception.
//
// SCHEDULER_ENABLED overrides it with exactly "true" or "false"; any other
// value — including unset — leaves this default alone, so a typo can never
// silently stop the sweeps.
const SchedulerEnabledDefault = true

// schedulerEnabled resolves the SCHEDULER_ENABLED override against the default
// above.
func schedulerEnabled() bool {
	switch os.Getenv("SCHEDULER_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return SchedulerEnabledDefault
	}
}

// LeadEscalationEmailsDefault is the built-in setting for the lead-escalation
// emails, used by every environment that does not override it. Off by default:
// this preserves the behaviour before the switch existed — audit already
// defaulted off (as AUDIT_LEAD_ESCALATION_ENABLED, which this replaces), and
// risk never sent a lead email at all — so turning it on is a deliberate
// per-environment opt-in.
//
// LEAD_ESCALATION_EMAILS_ENABLED overrides it with exactly "true" or "false".
const LeadEscalationEmailsDefault = false

// leadEscalationEmailsEnabled resolves the override against the default above.
// Any other value — including unset — leaves the default alone, so a typo can
// never silently start mailing leads.
func leadEscalationEmailsEnabled() bool {
	switch os.Getenv("LEAD_ESCALATION_EMAILS_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return LeadEscalationEmailsDefault
	}
}

// RiskReviewCompletionDefault is the built-in setting for the quarterly risk
// review button. Off by default: completing a review emails a report to many
// people and cannot be undone, so turning it on is a deliberate per-environment
// opt-in — and the routes answer 404 until it is.
//
// RISK_REVIEW_COMPLETION_ENABLED overrides it with exactly "true" or "false".
const RiskReviewCompletionDefault = false

// riskReviewCompletionEnabled resolves the override against the default above.
// Any other value — including unset — leaves the default alone, so a typo can
// never silently switch the feature on.
func riskReviewCompletionEnabled() bool {
	switch os.Getenv("RISK_REVIEW_COMPLETION_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return RiskReviewCompletionDefault
	}
}

// AuditReminderCCDefault is the built-in setting for copying the compliance
// admins on the audit reminder emails. Off by default, so current behaviour is
// unchanged until an environment opts in. AUDIT_REMINDER_CC_ENABLED overrides
// it with exactly "true" or "false".
const AuditReminderCCDefault = false

// AuditReminderDailyDefault is the built-in setting for the every-day audit
// reminders (internal review, under validation, population complete, awaiting
// sample, submitted sample). Off by default for the same reason as above.
// AUDIT_REMINDER_DAILY_ENABLED overrides it with exactly "true" or "false".
const AuditReminderDailyDefault = false

// AuditWorkflowRemindersDefault is the built-in setting for the workflow-aware
// reminders of Design and tracked OE controls (ultimate and individual deadlines). Off by
// default, so every environment keeps the existing reminders until it opts in.
// AUDIT_WORKFLOW_REMINDERS_ENABLED overrides it with exactly "true" or "false".
const AuditWorkflowRemindersDefault = false

// auditWorkflowRemindersEnabled resolves the override against the default above,
// the same way.
func auditWorkflowRemindersEnabled() bool {
	switch os.Getenv("AUDIT_WORKFLOW_REMINDERS_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return AuditWorkflowRemindersDefault
	}
}

// auditReminderCCEnabled resolves the override against the default above. Any
// other value — including unset — leaves the default alone, so a typo can
// never silently start copying admins.
func auditReminderCCEnabled() bool {
	switch os.Getenv("AUDIT_REMINDER_CC_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return AuditReminderCCDefault
	}
}

// auditReminderDailyEnabled resolves the override against the default above,
// the same way.
func auditReminderDailyEnabled() bool {
	switch os.Getenv("AUDIT_REMINDER_DAILY_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return AuditReminderDailyDefault
	}
}

// EmailNotificationsDefault is the built-in setting for the master email
// switch. On by default: email is the platform's only notification channel, so
// an environment sending no email at all is the exception. Set
// EMAIL_NOTIFICATIONS_ENABLED to exactly "false" to disable every send from
// both modules — see EmailConfig.Enabled.
const EmailNotificationsDefault = true

// emailNotificationsEnabled resolves EMAIL_NOTIFICATIONS_ENABLED against the
// default above. Any other value — including unset — leaves the default alone,
// so a typo can never silently mute every notification.
func emailNotificationsEnabled() bool {
	switch os.Getenv("EMAIL_NOTIFICATIONS_ENABLED") {
	case "true":
		return true
	case "false":
		return false
	default:
		return EmailNotificationsDefault
	}
}

// EmailConfig holds the connection details for the shared email-sending
// service (email-service), used to notify a risk's owner when the risk is
// created. Normally required (mustEnv) like HREntityConfig: unlike AI
// validation, a misconfigured notifier fails silently from the product's
// perspective (nobody gets told the risk exists), so this is treated as
// load-bearing rather than optional — EXCEPT when Enabled is false, where the
// five service fields are relaxed to optional (see Load) because a disabled
// client never reads them.
//
// The service's own code (service.bal) has no inbound auth check, but the
// real Choreo-hosted instance sits behind API Manager with OAuth2
// client-credentials, same as HREntityConfig — ClientID/ClientSecret/TokenURL
// are required for real calls to succeed.
//
// "lead" (used throughout both modules for the recipient of an escalation
// email) means a person's HR line manager, resolved from the HR entity's
// managerEmail — frozen per-escalation in risk, resolved per-sweep in audit.
type EmailConfig struct {
	ServiceURL      string
	FromAddress     string
	FrontendBaseURL string
	// OneWSO2WebappURL is One WSO2's public origin (ONE_WSO2_WEBAPP_URL). The
	// Risk Hub UI lives there now, not in this repo's webapp, so every risk
	// email link is built from it, as are audit links for internal recipients.
	// FrontendBaseURL serves audit links for external auditors, who stay on the
	// grc-platform webapp.
	OneWSO2WebappURL string
	ClientID         string
	ClientSecret     string
	TokenURL         string
	// Enabled is the master switch (EMAIL_NOTIFICATIONS_ENABLED). When false,
	// emailer.Client short-circuits every send to a no-op before any token
	// fetch or HTTP call — no module sends any email. Upstream work
	// (recipient resolution, lead resolution, compliance-admin lookups, the
	// daily sweeps) still runs; only the send is suppressed.
	Enabled bool
}

// AIValidationConfig configures the in-process AI Validation trigger
// (internal/audit/aivalidation), which calls the Anthropic API directly and
// holds ANTHROPIC_API_KEY in this backend. When Enabled is false the backend
// never calls the LLM.
type AIValidationConfig struct {
	Enabled bool
	// APIKey is ANTHROPIC_API_KEY — the same credential AIGatewayConfig.APIKey
	// holds, read once and shared by both configs (see AIGatewayConfig's doc
	// comment for why this isn't two separate env vars).
	APIKey string
	// BaseURL overrides the Anthropic API root (ANTHROPIC_BASE_URL), e.g. an
	// AI gateway; "" means the public Anthropic API. The gateway manages
	// model selection itself — there is no model override here; llm.Client
	// always sends llm.DefaultModel, a fixed value the Anthropic SDK's
	// request shape requires but which the gateway is free to ignore.
	BaseURL string
	// Per-job timeout and worker-pool size are NOT here — they're engineering
	// tuning knobs with no real per-environment variance, so they're Go
	// constants (aivalidation.JobTimeout, the unexported maxConcurrent)
	// instead of two more env vars every deployment has to keep in step.
}

// AIGatewayConfig configures the synchronous call to Claude via the WSO2 AI
// Gateway, for the Risk Hub's AI suggestion features. BaseURL/APIKey are
// ANTHROPIC_BASE_URL/ANTHROPIC_API_KEY — the same two env vars
// AIValidationConfig reads, not a separate pair: both configs ultimately talk
// to the same WSO2 AI Gateway endpoint, so there is one connection/credential
// to manage, not two that have to be kept in step with each other. Each
// suggestion feature still gets its own enable switch, deliberately not one
// shared flag: they have different rollout timelines, different cost/risk
// profiles (categorisation is one cheap text call; likelihood uses
// web_search/web_fetch and a quarterly sweep across every APPROVED
// risk), and this repo's own convention is per-feature switches
// (AIValidationConfig.Enabled is its own independent flag too, not folded
// into anything broader). CategorizationEnabled gates
// /risks/categories/suggest; LikelihoodEnabled gates /risks/likelihood/suggest
// and the quarterly re-check sweep; ActionPlanEnabled gates
// /risks/action-plans/suggest.
type AIGatewayConfig struct {
	BaseURL               string
	APIKey                string
	CategorizationEnabled bool
	LikelihoodEnabled     bool
	ActionPlanEnabled     bool
}

// IdPConfig describes one trusted identity provider (Asgardeo organization).
// Tokens are validated against the matching issuer's JWKS/audience only.
//
// Audiences is a set, not a single value, because more than one frontend
// application can front the same backend — each Asgardeo application mints
// tokens carrying its own client ID as `aud`, so accepting a second app means
// accepting a second audience. A token matching ANY entry is accepted
// (jwt.WithAudience's any-of semantics).
//
// It is deliberately a list on ONE IdP rather than a second IdPConfig: the
// runtime map in middleware.Auth is keyed by issuer, and applications in the
// same Asgardeo organization share an issuer, so a second entry would silently
// overwrite the first instead of adding an alternative.
type IdPConfig struct {
	Issuer       string
	JWKSEndpoint string
	Audiences    []string
}

type AuthConfig struct {
	// IdPs holds every trusted issuer. Empty when TokenValidatorEnabled is false (local dev decodes tokens without verification).
	IdPs                  []IdPConfig
	ClockSkew             time.Duration
	TokenValidatorEnabled bool
	// InternalEmailDomains decides whether a caller is internal. From
	// AUTH_INTERNAL_EMAIL_DOMAINS, which only defaults to SCIM_USER_DOMAIN and
	// never reads it — that one is the directory cache's filter, and sharing
	// it would let a cache tweak lock the company out.
	InternalEmailDomains []string
}

// HREntityConfig holds the connection details for the WSO2 HR entity GraphQL
// service (hr_entity), used to look up employees for the Risk module's
// "Risk Identified By: Employee" field. Employee data is never stored in the
// GRC platform's own database — it is fetched live on every search.
// GraphQLURL points at the real service on Choreo in production, or a local
// mock server during development; the code is identical either way.
type HREntityConfig struct {
	GraphQLURL   string
	TokenURL     string
	ClientID     string
	ClientSecret string
}

// SCIMConfig holds the connection details for calling Asgardeo's own SCIM2
// API directly, which this platform uses as its identity directory:
// resolving an email to a person's Asgardeo id, and a uuid back to their
// name. A security review required that the platform stop storing names and
// emails, so this is where both now come from.
//
// Internal users and external auditors live in genuinely separate Asgardeo
// organizations (see internal/scim.NewClient vs NewExternalClient), each
// with its own OAuth2 app registration — hence the separate
// SCIM_INTERNAL_*/SCIM_EXTERNAL_* env vars per org below (Org/ClientID/
// ClientSecret/Scopes fields, unprefixed here since they're already
// disambiguated by sitting next to their External* siblings). BaseURL is the
// one thing shared: both orgs sit under the same Asgardeo API root
// (https://api.asgardeo.io), just a different /t/{org}/... tenant path.
//
// TokenURL and ExternalTokenURL have no env var: SCIMTokenURL derives them
// from BaseURL and the org, so they cannot drift out of step with it.
//
// Optional, unlike HREntityConfig. An unset BaseURL disables directory
// lookups rather than failing startup: local development frequently runs
// without Asgardeo credentials, and the flows that use it are written to
// degrade (a user is provisioned without a uuid) rather than break. Configure
// it in every deployed environment.
//
// Scopes/ExternalScopes are space-separated OAuth2 scope strings. Only
// internal_user_mgt_view and internal_user_mgt_list are requested — this
// client only ever searches users, never groups/bulk/update, even though the
// underlying Asgardeo app may be authorised for more. Asgardeo silently
// drops a scope the application is not authorised for rather than failing
// the token request, so a missing grant appears as a 403 at call time rather
// than a startup failure.
//
// UserDomain is the email-domain suffix the directory's bulk cache is scoped
// to (see internal/directory.Service.StartBulkRefresh). An unfiltered
// users-search returns the whole org — 300,000+ records last checked,
// overwhelmingly load-test accounts — and this deployment's directory has no
// working "active" filter to narrow that with, so a domain suffix is what
// keeps the cache to real employees instead. Internal-org only: the bulk
// cache has no external-org equivalent (see internal/directory.Service.LookupTyped).
type SCIMConfig struct {
	BaseURL string

	Org          string
	ClientID     string
	ClientSecret string
	TokenURL     string
	Scopes       string

	ExternalOrg          string
	ExternalClientID     string
	ExternalClientSecret string
	ExternalTokenURL     string
	ExternalScopes       string

	UserDomain string
}

// Configured reports whether enough is set to build a working internal-org
// client. Independent of ExternalConfigured — local dev or a partial
// rollout can have Asgardeo credentials for one org without the other, and
// each client degrades to "unknown" on its own when unset (see
// internal/scim.Client's nil-tolerance).
//
// Satisfied by credentials alone: TokenURL is derived from BaseURL and Org, so
// testing it here could never fail. An environment that previously forgot
// SCIM_INTERNAL_TOKEN_URL and silently ran with no directory now gets a
// client — deliberately (see TestLoadSCIMConfiguredWithoutTokenURLVar).
func (c SCIMConfig) Configured() bool {
	return c.BaseURL != "" && c.Org != "" && c.ClientID != "" && c.ClientSecret != ""
}

// ExternalConfigured is Configured for the external-org client.
func (c SCIMConfig) ExternalConfigured() bool {
	return c.BaseURL != "" && c.ExternalOrg != "" &&
		c.ExternalClientID != "" && c.ExternalClientSecret != ""
}

// Load reads configuration from environment variables.
//
// There is no database configuration: the backend reaches all data through the
// Compliance Entity, so DB_DSN is neither read nor required.
// AUTH_JWKS_ENDPOINT, AUTH_ISSUER, and AUTH_AUDIENCE are only required when
// AUTH_TOKEN_VALIDATOR_ENABLED is true (the default). They are not needed for
// local development (set AUTH_TOKEN_VALIDATOR_ENABLED=false).
//
// AUTH_TOKEN_VALIDATOR_ENABLED=false is a full auth bypass, not just a
// signature-check toggle: middleware.Auth decodes the token without
// verifying it AND, because privStore is never built in this mode
// (cmd/server/main.go), auth.HasPrivilege/HasPrivilegeIn answer true for
// every check — allow-all. Requiring APP_ENV=local alongside it closes one
// specific gap: a *single* mistyped or copy-pasted env var (e.g. an entire
// local .env pasted into a Choreo environment) can no longer silently open
// this bypass — the server now crashes loudly at boot instead. It is not a
// defence against someone who can already write to the same Choreo variable
// store deliberately setting both vars together; that requires either
// restricting who can write AUTH_TOKEN_VALIDATOR_ENABLED/APP_ENV in each
// deployed environment, or removing the unverified-decode path from
// non-local builds entirely (a build-tag split around the ParseUnverified
// branch in middleware/auth.go — tracked as a follow-up, not done here).
func Load() (Config, error) {
	tokenValidatorEnabled := os.Getenv("AUTH_TOKEN_VALIDATOR_ENABLED") != "false"
	if !tokenValidatorEnabled && os.Getenv("APP_ENV") != "local" {
		return Config{}, fmt.Errorf(
			"AUTH_TOKEN_VALIDATOR_ENABLED=false disables JWT signature verification and every " +
				"privilege check (allow-all); refusing to start without APP_ENV=local also set, so " +
				"this doesn't take effect from a single accidentally-set variable")
	}

	scimUserDomain := envOrDefault("SCIM_USER_DOMAIN", "wso2.com")
	internalEmailDomains, err := loadInternalEmailDomains(scimUserDomain)
	if err != nil {
		return Config{}, err
	}

	authCfg := AuthConfig{
		ClockSkew:             5 * time.Second,
		TokenValidatorEnabled: tokenValidatorEnabled,
		InternalEmailDomains:  internalEmailDomains,
	}
	if tokenValidatorEnabled {
		idps, err := loadIdPs()
		if err != nil {
			return Config{}, err
		}
		authCfg.IdPs = idps
	}

	portalAudience := strings.TrimSpace(os.Getenv("PORTAL_AUTH_AUDIENCE"))
	portalClients, err := parsePortalClients(os.Getenv("PORTAL_CLIENTS"))
	if err != nil {
		return Config{}, err
	}
	// Both halves or neither — a half-configured portal must fail at startup.
	if (portalAudience == "") != (len(portalClients) == 0) {
		return Config{}, fmt.Errorf("PORTAL_AUTH_AUDIENCE and PORTAL_CLIENTS must be set together or not at all")
	}
	// Issuer and keys are shared by construction, so `aud` is the only thing
	// separating a portal token from a webapp user token — a collision merges
	// the two token families. Checked against every accepted user audience, not
	// just the first: adding a second frontend application to AUTH_AUDIENCE must
	// not be able to quietly re-open this hole.
	for _, idp := range authCfg.IdPs {
		for _, aud := range idp.Audiences {
			if portalAudience != "" && portalAudience == aud {
				return Config{}, fmt.Errorf("PORTAL_AUTH_AUDIENCE must differ from every AUTH_AUDIENCE entry (%q)", aud)
			}
		}
	}

	complianceEntityBaseURL, err := mustEnv("COMPLIANCE_ENTITY_BASE_URL")
	if err != nil {
		return Config{}, err
	}

	hrEntityGraphQLURL, err := mustEnv("HR_ENTITY_GRAPHQL_URL")
	if err != nil {
		return Config{}, err
	}
	hrEntityTokenURL, err := mustEnv("HR_ENTITY_TOKEN_URL")
	if err != nil {
		return Config{}, err
	}
	hrEntityClientID, err := mustEnv("HR_ENTITY_CLIENT_ID")
	if err != nil {
		return Config{}, err
	}
	hrEntityClientSecret, err := mustEnv("HR_ENTITY_CLIENT_SECRET")
	if err != nil {
		return Config{}, err
	}

	// FRONTEND_BASE_URL stays required regardless of the email switch — it is
	// also the CORS-allowed origin (see CORSAllowedOrigin below).
	frontendBaseURLRaw, err := mustEnv("FRONTEND_BASE_URL")
	if err != nil {
		return Config{}, err
	}
	// Same origin check as ONE_WSO2_WEBAPP_URL below, and this one matters more:
	// an Access-Control-Allow-Origin carrying a trailing slash matches no
	// browser Origin at all, since an Origin header never has one.
	frontendBaseURL, err := mustOrigin("FRONTEND_BASE_URL", frontendBaseURLRaw)
	if err != nil {
		return Config{}, err
	}
	// Required regardless of the email switch too, so a deployment missing it
	// fails at startup instead of sending risk links that 404.
	oneWSO2WebappURL, err := mustEnv("ONE_WSO2_WEBAPP_URL")
	if err != nil {
		return Config{}, err
	}
	oneWSO2WebappOrigin, err := mustOrigin("ONE_WSO2_WEBAPP_URL", oneWSO2WebappURL)
	if err != nil {
		return Config{}, err
	}

	// EMAIL_NOTIFICATIONS_ENABLED=false relaxes the five email-service vars
	// from required to optional: a disabled emailer.Client never reads them,
	// which makes "run with no email" a first-class mode for local dev and CI.
	// Any other value keeps them required — a half-configured notifier is
	// worse than a loud startup failure.
	emailEnabled := emailNotificationsEnabled()
	emailEnv := mustEnv
	if !emailEnabled {
		emailEnv = func(key string) (string, error) { return os.Getenv(key), nil }
	}
	emailServiceURL, err := emailEnv("EMAIL_SERVICE_URL")
	if err != nil {
		return Config{}, err
	}
	emailFromAddress, err := emailEnv("EMAIL_FROM_ADDRESS")
	if err != nil {
		return Config{}, err
	}
	emailClientID, err := emailEnv("EMAIL_CLIENT_ID")
	if err != nil {
		return Config{}, err
	}
	emailClientSecret, err := emailEnv("EMAIL_CLIENT_SECRET")
	if err != nil {
		return Config{}, err
	}
	emailTokenURL, err := emailEnv("EMAIL_TOKEN_URL")
	if err != nil {
		return Config{}, err
	}

	// Token endpoints are derived, not configured — see SCIMTokenURL. The
	// trailing slash is stripped here rather than in the helper because
	// scim.Client concatenates this same BaseURL raw.
	scimBaseURL := NormalizeBaseURL(os.Getenv("SCIM_BASE_URL"))
	scimInternalOrg := os.Getenv("SCIM_INTERNAL_ORG")
	scimExternalOrg := os.Getenv("SCIM_EXTERNAL_ORG")

	return Config{
		Port:                    listenAddr(os.Getenv("PORT")),
		Auth:                    authCfg,
		ComplianceEntityBaseURL: complianceEntityBaseURL,
		HREntity: HREntityConfig{
			GraphQLURL:   hrEntityGraphQLURL,
			TokenURL:     hrEntityTokenURL,
			ClientID:     hrEntityClientID,
			ClientSecret: hrEntityClientSecret,
		},
		SCIM: SCIMConfig{
			BaseURL:    scimBaseURL,
			UserDomain: scimUserDomain,

			Org:          scimInternalOrg,
			ClientID:     os.Getenv("SCIM_INTERNAL_CLIENT_ID"),
			ClientSecret: os.Getenv("SCIM_INTERNAL_CLIENT_SECRET"),
			TokenURL:     SCIMTokenURL(scimBaseURL, scimInternalOrg),
			Scopes:       envOrDefault("SCIM_INTERNAL_SCOPES", "internal_user_mgt_view internal_user_mgt_list"),

			ExternalOrg:          scimExternalOrg,
			ExternalClientID:     os.Getenv("SCIM_EXTERNAL_CLIENT_ID"),
			ExternalClientSecret: os.Getenv("SCIM_EXTERNAL_CLIENT_SECRET"),
			ExternalTokenURL:     SCIMTokenURL(scimBaseURL, scimExternalOrg),
			ExternalScopes:       envOrDefault("SCIM_EXTERNAL_SCOPES", "internal_user_mgt_view internal_user_mgt_list"),
		},
		// Derived from FRONTEND_BASE_URL rather than its own env var: both are
		// "the webapp's public origin", and having two meant one could be
		// correctly set (this one is mustEnv, so a typo fails startup loudly)
		// while the other silently defaulted to localhost — a deployment
		// could boot with email links pointing somewhere CORS doesn't trust.
		CORSAllowedOrigin: frontendBaseURL,
		AIValidation: AIValidationConfig{
			Enabled: os.Getenv("AI_VALIDATION_ENABLED") == "true",
			APIKey:  os.Getenv("ANTHROPIC_API_KEY"),
			BaseURL: os.Getenv("ANTHROPIC_BASE_URL"),
		},
		AIGateway: AIGatewayConfig{
			BaseURL:               os.Getenv("ANTHROPIC_BASE_URL"),
			APIKey:                os.Getenv("ANTHROPIC_API_KEY"),
			CategorizationEnabled: os.Getenv("AI_CATEGORIZATION_ENABLED") == "true",
			LikelihoodEnabled:     os.Getenv("AI_LIKELIHOOD_ENABLED") == "true",
			ActionPlanEnabled:     os.Getenv("AI_ACTION_PLAN_ENABLED") == "true",
		},
		Email: EmailConfig{
			ServiceURL:       emailServiceURL,
			FromAddress:      emailFromAddress,
			FrontendBaseURL:  frontendBaseURL,
			OneWSO2WebappURL: oneWSO2WebappOrigin,
			ClientID:         emailClientID,
			ClientSecret:     emailClientSecret,
			TokenURL:         emailTokenURL,
			Enabled:          emailEnabled,
		},
		LeadEscalationEmailsEnabled:   leadEscalationEmailsEnabled(),
		RiskReviewCompletionEnabled:   riskReviewCompletionEnabled(),
		AuditReminderCCEnabled:        auditReminderCCEnabled(),
		AuditReminderDailyEnabled:     auditReminderDailyEnabled(),
		AuditWorkflowRemindersEnabled: auditWorkflowRemindersEnabled(),
		SchedulerEnabled:              schedulerEnabled(),
		Portal:                        PortalConfig{Audience: portalAudience, Clients: portalClients},
		UserGuideURL:                  os.Getenv("GRC_USER_GUIDE_URL"),
		RiskProcedureURL:              os.Getenv("GRC_RISK_PROCEDURE_URL"),
		ComplianceURL:                 os.Getenv("GRC_COMPLIANCE_URL"),
		ComplianceCalendarURL:         os.Getenv("GRC_COMPLIANCE_CALENDAR_URL"),
	}, nil
}

// loadIdPs builds the trusted-issuer list from the environment — one IdP, whose
// audience set may name more than one frontend application.
func loadIdPs() ([]IdPConfig, error) {
	idp1 := IdPConfig{}
	var err error
	if idp1.JWKSEndpoint, err = mustEnv("AUTH_JWKS_ENDPOINT"); err != nil {
		return nil, err
	}
	if idp1.Issuer, err = mustEnv("AUTH_ISSUER"); err != nil {
		return nil, err
	}
	rawAudience, err := mustEnv("AUTH_AUDIENCE")
	if err != nil {
		return nil, err
	}
	if idp1.Audiences, err = parseAudiences(rawAudience); err != nil {
		return nil, err
	}
	return []IdPConfig{idp1}, nil
}

// parseAudiences splits AUTH_AUDIENCE on commas. A single value — the common
// case — parses to a one-element set, so a deployment that never adds a second
// application is unaffected.
//
// An empty element is a startup failure rather than something to skip, for the
// same reason loadInternalEmailDomains rejects one: a stray comma would
// otherwise add "" to the accepted set, and a token carrying an empty `aud`
// would authenticate. Duplicates are dropped so the error above stays about
// the real collision rather than a repeated value.
//
// Kept separate from loadInternalEmailDomains despite the similar shape,
// because the two disagree on the thing that matters: that one lowercases,
// since domains are case-insensitive, and an audience MUST NOT be lowercased —
// an Asgardeo client ID is a case-sensitive opaque identifier, so normalising
// one would reject every token from that application. Folding both into a
// shared splitter would leave that difference as a caller-supplied argument
// that reads like formatting and behaves like an auth control.
func parseAudiences(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	auds := make([]string, 0, len(parts))
	for _, p := range parts {
		a := strings.TrimSpace(p)
		if a == "" {
			return nil, fmt.Errorf(
				"AUTH_AUDIENCE contains an empty audience (check for a stray comma): %q", raw)
		}
		if _, dup := seen[a]; dup {
			continue
		}
		seen[a] = struct{}{}
		auds = append(auds, a)
	}
	return auds, nil
}

// loadInternalEmailDomains reads AUTH_INTERNAL_EMAIL_DOMAINS, comma-separated,
// falling back to the SCIM user domain. Empty set and empty element are both
// startup failures: the first 403s the whole company, the second (a stray
// comma) matches any address with an empty domain part, failing open.
func loadInternalEmailDomains(scimUserDomain string) ([]string, error) {
	raw := envOrDefault("AUTH_INTERNAL_EMAIL_DOMAINS", scimUserDomain)
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf(
			"AUTH_INTERNAL_EMAIL_DOMAINS (or SCIM_USER_DOMAIN, its default) resolved to an empty set; " +
				"every caller would be classified external and blocked from all but the audit routes")
	}
	parts := strings.Split(raw, ",")
	domains := make([]string, 0, len(parts))
	for _, p := range parts {
		d := strings.ToLower(strings.TrimSpace(p))
		if d == "" {
			return nil, fmt.Errorf(
				"AUTH_INTERNAL_EMAIL_DOMAINS contains an empty domain (check for a stray comma): %q", raw)
		}
		domains = append(domains, d)
	}
	return domains, nil
}

// DefaultPort is used whenever PORT carries no port number. It lives here
// rather than at the call site so "unset" and "blank" cannot diverge.
const DefaultPort = "8081"

// listenAddr turns a bare PORT ("8081", matching component.yaml and the
// entity's SERVER_PORT) into the colon-prefixed address net.Listen requires —
// net.Listen("tcp", "8081") fails with "missing port in address".
//
// A value already containing a colon passes through, so an environment still
// holding the old ":8081" keeps booting. Whitespace is trimmed: a trailing
// space in a web console's variable editor is invisible but fatal.
//
// A value that trims away to nothing — "", " ", or a lone ":" — falls back to
// DefaultPort rather than yielding ":". net.Listen accepts ":" as "any free
// port", so a blank PORT would otherwise bind a random one and start cleanly,
// leaving a healthy-looking service nothing can reach.
func listenAddr(port string) string {
	port = strings.TrimSpace(port)
	if port == "" || port == ":" {
		return ":" + DefaultPort
	}
	if strings.Contains(port, ":") {
		return port
	}
	return ":" + port
}

// NormalizeBaseURL trims whitespace and any trailing slash from an API root so
// every consumer that concatenates a path onto it agrees. Load applies it to
// SCIM_BASE_URL; the cmd/backfill-* tools must apply it too, since they pass
// the value to both SCIMTokenURL and scim.NewClient.
func NormalizeBaseURL(u string) string {
	return strings.TrimSuffix(strings.TrimSpace(u), "/")
}

// mustOrigin normalizes raw and insists it is a bare origin — scheme, host and
// nothing else. Two mistakes it turns into a startup failure instead of broken
// email links, neither of which mustEnv catches on its own:
//
//   - whitespace only, which normalizes to "" and makes every link relative
//     ("/security/risk/registers?riskId=1") and so dead in a mail client;
//   - an origin that already carries the path the caller appends
//     (".../security"), which doubles it into a 404.
func mustOrigin(key, raw string) (string, error) {
	origin := NormalizeBaseURL(raw)
	u, err := url.Parse(origin)
	if err != nil {
		return "", fmt.Errorf("%s is not a valid URL: %w", key, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s must be an absolute http(s) origin, got %q", key, raw)
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%s must be an origin with no path, query or fragment, got %q", key, raw)
	}
	return origin, nil
}

// SCIMTokenURL builds one Asgardeo org's OAuth2 token endpoint:
// {baseURL}/t/{org}/oauth2/token — the same shape internal/scim.Client uses for
// /t/{org}/scim2/Users/.search. Replaces the hand-maintained
// SCIM_INTERNAL_TOKEN_URL / SCIM_EXTERNAL_TOKEN_URL, which could drift from
// their org. Exported for the cmd/backfill-* tools, which bypass Load.
//
// baseURL must have no trailing slash — Load normalises it, since scim.Client
// concatenates the same value raw. Returns "" if either input is empty, so
// Configured still reports false.
func SCIMTokenURL(baseURL, org string) string {
	if baseURL == "" || org == "" {
		return ""
	}
	return baseURL + "/t/" + org + "/oauth2/token"
}

func mustEnv(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("required environment variable is not set: %s", key)
	}
	return v, nil
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
