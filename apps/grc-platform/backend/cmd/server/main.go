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

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	adminentity "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/admin/entity"
	adminhandler "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/admin/handler"
	audithandler "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/handler"
	auditjob "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/job"
	auditentity "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/repository/entity"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/config"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/directory"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/hrentity"
	metahandler "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/meta/handler"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/middleware"
	portalhandler "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/portal/handler"
	riskhandler "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/handler"
	riskjob "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/job"
	riskentity "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/repository/entity"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/scheduler"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/scim"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/adminactivity"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/entityclient"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/file"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
	userentity "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/user/entity"
	userhandler "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/user/handler"
)

func main() {
	middleware.ConfigureLogger()

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", "err", err)
		os.Exit(1)
	}

	// File operations go through the Compliance Entity (which holds the Azure key);
	// the backend never talks to Azure directly.
	fileSvc := file.NewService(cfg.ComplianceEntityBaseURL)

	// Typed HTTP client to the Compliance Entity for data access (migrating the
	// backend off direct MySQL, stage by stage).
	entityCli := entityclient.New(cfg.ComplianceEntityBaseURL)

	// Cancelled on SIGINT/SIGTERM. Established before the privilege store so
	// that store's periodic reload goroutine lives for the whole process and
	// stops only at shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Grants are read from (and, via the Admin Console, written to) the entity
	// on every call and never cached: role→privilege changes only on a deploy
	// (hence privStore's 15-minute refresh below), but a revoked grant must
	// take effect immediately, and a newly-created one must be usable right
	// away. Built unconditionally — deliberately NOT gated on
	// TokenValidatorEnabled like privStore below: it's a plain entity HTTP
	// client with no dependency on token verification, and the Admin
	// Console's grant editor (internal/admin/handler) needs a working one
	// even in local dev with TokenValidatorEnabled=false, same as it needs a
	// working entity client for everything else it does. Gating this the
	// same way privStore is gated silently 500s every grant create/revoke in
	// local dev — which is exactly the mode most manual admin-console testing
	// runs in.
	grantRepo := grant.NewRepository(entityCli)

	// One Admin Activity Log client, shared by the admin/risk/audit handlers.
	activityLog := adminactivity.NewClient(entityCli)

	// Load the role→privilege mapping from the Compliance Entity. Built after
	// entityCli because it needs it.
	// When TokenValidatorEnabled=false (local dev), skip loading — HasPrivilege returns true for all checks.
	// When TokenValidatorEnabled=true (production), load is required — exit if it fails.
	// privilege.New bounds the initial load itself; ctx here governs only the
	// lifetime of its background refresh.
	var privStore *privilege.Store
	if cfg.Auth.TokenValidatorEnabled {
		privStore, err = privilege.New(ctx, entityCli)
		if err != nil {
			slog.Error("failed to load privilege mapping from the Compliance Entity", "err", err)
			os.Exit(1)
		}
		slog.Info("privilege store loaded")
	}

	hrClient := hrentity.NewClient(cfg.HREntity.GraphQLURL, cfg.HREntity.TokenURL, cfg.HREntity.ClientID, cfg.HREntity.ClientSecret)

	// The identity directory. Left nil when unconfigured, which the client
	// tolerates by answering "no such user" — see scim.Client.LookupByEmail.
	// Local development without Asgardeo credentials then provisions users
	// without a uuid instead of failing.
	// scimExternalClient resolves user_type=EXTERNAL identities (external
	// auditors), which live in a separate Asgardeo org from scimClient's —
	// see internal/scim.NewExternalClient. Only Audit has external users
	// today; Risk keeps resolving everyone through scimClient/dirSvc's
	// existing internal-only Lookup/LookupAll, untouched by this.
	// Configured/ExternalConfigured are independent: a deployment can have
	// Asgardeo credentials for one org without the other, and each client
	// degrades to "unknown" on its own when unset.
	var scimClient, scimExternalClient *scim.Client
	if cfg.SCIM.Configured() {
		scimClient = scim.NewClient(cfg.SCIM.BaseURL, cfg.SCIM.TokenURL,
			cfg.SCIM.ClientID, cfg.SCIM.ClientSecret, cfg.SCIM.Scopes, cfg.SCIM.Org)
	} else {
		slog.Warn("SCIM internal org is not configured; users will be provisioned without an Asgardeo uuid, " +
			"risk notifications will have no deliverable recipients, and the Risk Owner / " +
			"Management Approver pickers will return no candidates")
	}
	if cfg.SCIM.ExternalConfigured() {
		scimExternalClient = scim.NewExternalClient(cfg.SCIM.BaseURL, cfg.SCIM.ExternalTokenURL,
			cfg.SCIM.ExternalClientID, cfg.SCIM.ExternalClientSecret, cfg.SCIM.ExternalScopes, cfg.SCIM.ExternalOrg)
	} else {
		slog.Warn("SCIM external org is not configured; external auditor identities will not resolve")
	}

	// One directory for the whole process, so its cache is shared across every
	// request rather than rebuilt per call site.
	dirSvc := directory.NewWithExternal(scimClient, scimExternalClient, directory.DefaultTTL, directory.DefaultExternalTTL)
	if scimClient != nil && cfg.SCIM.UserDomain != "" {
		// Warms a bulk snapshot so Lookup/LookupAll skip the per-uuid SCIM
		// call: once now, then daily at DefaultBulkRefreshHourUTC. Off the
		// startup path — the first fetch is synchronous against a remote that
		// can cold-start slowly, and blocking here would delay /health.
		go dirSvc.StartBulkRefresh(ctx, cfg.SCIM.UserDomain, directory.DefaultBulkRefreshHourUTC)
	}

	userDeps := userhandler.Deps{
		Users:    userentity.NewRepository(entityCli),
		HREntity: hrClient,
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	if !cfg.Email.Enabled {
		slog.Warn("email notifications disabled (EMAIL_NOTIFICATIONS_ENABLED=false); neither module will send email")
	}
	// AUDIT_LEAD_ESCALATION_ENABLED was renamed to LEAD_ESCALATION_EMAILS_ENABLED
	// (now covering both modules). The old name is no longer read at all, so an
	// environment still exporting it =true would silently lose the feature on
	// deploy — warn loudly instead of going quiet.
	if os.Getenv("AUDIT_LEAD_ESCALATION_ENABLED") != "" {
		slog.Warn("AUDIT_LEAD_ESCALATION_ENABLED is ignored; use LEAD_ESCALATION_EMAILS_ENABLED")
	}

	userhandler.RegisterRoutes(mux, userDeps)
	riskDeps := buildRiskDeps(entityCli, fileSvc, hrClient, grantRepo, dirSvc, scimClient, cfg.Email, cfg.LeadEscalationEmailsEnabled, cfg.RiskReviewCompletionEnabled, activityLog, cfg.AIGateway)
	// Overdue-risk escalation sweep. Constructed here regardless of
	// SCHEDULER_ENABLED: the scheduler below runs it on the daily tick, and
	// riskDeps.TriggerEscalationJob exposes the same RunOnce behind
	// POST /api/v1/risks/escalations/run for QA/ops — mirrors auditDeps.
	// TriggerReminderJob. Wired before RegisterRoutes so the handler sees it.
	escalationJob := riskjob.NewEscalationJob(riskDeps.Risk, riskDeps.Escalation, riskDeps.NotifyEscalationSync).WithHistory(riskDeps.RecordAutoEscalation)
	riskDeps.TriggerEscalationJob = escalationJob.RunOnce
	// Due-date reminder sweep — the lead-up to that escalation: 15 days out, 5
	// days out and on the day, per the risk's effective level. Constructed the
	// same way and for the same reasons as the escalation job above, with
	// POST /api/v1/risks/reminders/run as its manual trigger. Its claim
	// repository is built here rather than carried on riskDeps: no handler
	// reads risk_reminder, only this sweep does.
	riskReminderJob := riskjob.NewReminderJob(
		riskDeps.Risk,
		riskentity.NewReminderRepository(entityCli),
		riskDeps.SendDueReminderSync,
	)
	riskDeps.TriggerReminderJob = riskReminderJob.RunOnce
	// Quarterly Likelihood re-check sweep — registered as an ordinary daily
	// scheduler.Sweep like the two above; it self-gates on both
	// AI_LIKELIHOOD_ENABLED and the quarter-end window, so most days it's a
	// no-op. See internal/risk/job/likelihood_recheck_job.go.
	likelihoodRecheckJob := riskjob.NewLikelihoodRecheckJob(
		riskDeps.Risk,
		riskDeps.Risk,
		riskDeps.LikelihoodSuggestion,
		func() bool { return cfg.AIGateway.LikelihoodEnabled },
	)
	riskDeps.TriggerLikelihoodRecheckJob = likelihoodRecheckJob.RunOnce
	riskhandler.RegisterRoutes(mux, riskDeps)
	metahandler.RegisterRoutes(mux, metahandler.Deps{
		UserGuideURL:          cfg.UserGuideURL,
		RiskProcedureURL:      cfg.RiskProcedureURL,
		ComplianceURL:         cfg.ComplianceURL,
		ComplianceCalendarURL: cfg.ComplianceCalendarURL,
		NamedOnRisk:           riskDeps.CallerNamedOnRisk,
	})
	// The HR client reaches the audit module only when lead-escalation emails
	// are on; nil otherwise, so no lead (line manager) is ever resolved there.
	var auditHRClient *hrentity.Client
	if cfg.LeadEscalationEmailsEnabled {
		auditHRClient = hrClient
	}
	auditDeps := buildAuditDeps(fileSvc, entityCli, cfg.AIValidation, cfg.Email, grantRepo, dirSvc, auditHRClient, activityLog)
	reminderJob := auditjob.NewReminderJob(auditDeps.Audit, auditDeps.Control, auditDeps.Notification, auditDeps.SendReminderDigestSync).
		WithAdminAlerts(auditDeps.ReminderAdminIDs, auditDeps.SendOverdueAdminDigestSync, auditDeps.ResolveUserNames)
	if cfg.LeadEscalationEmailsEnabled {
		reminderJob = reminderJob.WithLeadAlerts(auditDeps.ResolveOwnerLeads, auditDeps.SendOverdueLeadDigestSync)
		slog.Info("lead-escalation emails enabled (audit overdue digest + risk escalation notice)")
	}
	if cfg.AuditReminderCCEnabled {
		reminderJob = reminderJob.WithAdminCC(auditDeps.ReminderAdminCCEmails, auditDeps.SendReminderDigestCCSync, auditDeps.SendOverdueLeadDigestCCSync)
		slog.Info("audit reminder CC enabled (compliance admins copied on assignee and lead emails)")
	}
	if cfg.AuditReminderDailyEnabled {
		reminderJob = reminderJob.WithDailyReminders()
		slog.Info("audit daily reminders enabled (review, validation and sample statuses remind every day)")
	}
	if cfg.AuditWorkflowRemindersEnabled {
		reminderJob = reminderJob.WithWorkflowReminders(auditDeps.SendUltimateLeadDigestSync)
		slog.Info("audit workflow reminders enabled (Design and tracked OE controls: ultimate and individual deadlines)")
	}
	auditDeps.TriggerReminderJob = reminderJob.RunOnce
	audithandler.RegisterRoutes(mux, auditDeps)
	// Constructed regardless of SCHEDULER_ENABLED, like the two sweeps above: the
	// manual trigger is how a deployment verifies the sync against real Asgardeo.
	// The sync can only disable users it sees through SCIM — the bulk snapshot
	// for internal users, a per-uuid lookup for external ones. With neither org
	// configured it is inert, so leave it unwired: the manual endpoint answers
	// 503 and no sweep is scheduled.
	adminRepo := adminentity.NewRepository(entityCli)
	var triggerDirectorySync func(overrideLimit bool) bool
	var runDirectorySync func(context.Context) error
	if scimClient != nil || scimExternalClient != nil {
		directorySyncJob := buildDirectorySyncJob(adminRepo, userDeps.Users, dirSvc,
			&auditDeps, &riskDeps, activityLog, cfg.Email.Enabled)
		triggerDirectorySync = directorySyncJob.Trigger
		runDirectorySync = directorySyncJob.RunOnce
	} else {
		slog.Warn("directory status sync not wired: no SCIM org configured; " +
			"POST /api/v1/admin/directory-sync/run returns 503 and no sweep is scheduled")
	}
	adminhandler.RegisterRoutes(mux, adminhandler.Deps{
		Admin:                adminRepo,
		Users:                userDeps.Users,
		Grants:               grantRepo,
		Directory:            dirSvc,
		ActivityLog:          activityLog,
		TriggerDirectorySync: triggerDirectorySync,
	})

	// Background sweeps, both fired daily at a fixed 02:30 UTC (08:00 Sri Lanka) by one shared
	// scheduler (internal/scheduler) so a single switch — SCHEDULER_ENABLED —
	// turns them on or off together. Every job (escalationJob,
	// riskReminderJob, reminderJob above) is constructed regardless of this
	// switch, so their manual-trigger endpoints (POST
	// /api/v1/risks/escalations/run, POST /api/v1/risks/reminders/run and
	// POST /api/v1/audits/reminders/run) keep working when it is off.
	//
	// jobCtx derives from ctx (the signal context) so a SIGINT/SIGTERM cancels
	// an in-flight scheduled sweep during the shutdown window, rather than
	// leaving it to be hard-killed when main returns. A sweep can run for up to
	// 30 minutes (job runTimeout); the manual-trigger goroutines deliberately
	// use their own context.Background() and are unaffected.
	jobCtx, jobCancel := context.WithCancel(ctx)
	defer jobCancel()
	if cfg.SchedulerEnabled {
		sweeps := []scheduler.Sweep{
			{Name: "overdue-risk-escalation", Run: escalationJob.RunOnce},
			{Name: "risk-due-date-reminders", Run: riskReminderJob.RunOnce},
			{Name: "risk-likelihood-recheck", Run: likelihoodRecheckJob.RunScheduled},
			{Name: "audit-due-date-reminders", Run: reminderJob.RunOnce},
		}
		if runDirectorySync != nil {
			// Several hours after the directory's own bulk refresh, so it reads
			// today's snapshot rather than yesterday's.
			sweeps = append(sweeps, scheduler.Sweep{Name: "directory-status-sync", Run: runDirectorySync})
		}
		go scheduler.New(scheduler.SweepHourUTC, scheduler.SweepMinuteUTC, sweeps...).Run(jobCtx)
	} else {
		slog.Warn("background scheduler disabled (SCHEDULER_ENABLED=false); " +
			"overdue-risk escalation, risk and audit due-date reminders and the directory status sync " +
			"will not run automatically")
	}
	// One IdP verifier (JWKS caches) shared by user auth and the portal ingress.
	var verifier *middleware.IdPVerifier
	if cfg.Auth.TokenValidatorEnabled {
		verifier, err = middleware.NewIdPVerifier(cfg.Auth.IdPs)
		if err != nil {
			slog.Error("failed to build IdP verifier", "err", err)
			os.Exit(1)
		}
	}

	var handler http.Handler = middleware.Auth(middleware.Config{
		IdPs:                  cfg.Auth.IdPs,
		ClockSkew:             cfg.Auth.ClockSkew,
		TokenValidatorEnabled: cfg.Auth.TokenValidatorEnabled,
		PrivilegeStore:        privStore,
		Grants:                grantRepo,
		// MUST be the same object Auth wraps below, or the guard authorises one
		// route table while another serves.
		Router:               mux,
		InternalEmailDomains: cfg.Auth.InternalEmailDomains,
		Verifier:             verifier,
	})(mux)

	// Evidence Portal M2M ingress (config.Config.PortalEnabled). Configured team
	// ids are checked against the live team list; an unknown id refuses the boot.
	if cfg.PortalEnabled() {
		resolvedClients, rErr := resolvePortalClients(ctx, auditentity.NewTeamRepository(entityCli), cfg.Portal.Clients)
		if rErr != nil {
			slog.Error("Evidence Portal client → team resolution failed", "err", rErr)
			os.Exit(1)
		}
		portalMux := http.NewServeMux()
		portalhandler.RegisterRoutes(portalMux, portalhandler.Deps{
			Submit:    &auditDeps,
			Audits:    auditDeps.Audit,
			Directory: dirSvc,
			Grants:    grantRepo,
			Controls:  auditentity.NewPortalControlReader(entityCli),
		})
		portalChain := middleware.PortalGlobalIngressRateLimit(
			middleware.ClientCredentials(middleware.ClientCredConfig{
				Verifier:  verifier,
				Audience:  cfg.Portal.Audience,
				Clients:   resolvedClients,
				ClockSkew: cfg.Auth.ClockSkew,
			})(middleware.PortalPerClientRateLimit(portalMux)),
		)
		handler = portalPrefixDispatch(portalChain, handler)
		slog.Info("Evidence Portal ingress mounted", "clients", len(resolvedClients))
	}

	handler = middleware.SecurityHeaders(
		middleware.CORS(cfg.CORSAllowedOrigin)(
			middleware.CorrelationID(middleware.Logger(handler))))

	ln, err := net.Listen("tcp", cfg.Port)
	if err != nil {
		slog.Error("failed to bind", "addr", cfg.Port, "err", err)
		os.Exit(1)
	}
	// Log the address actually bound, not the configured one: they differ
	// whenever the kernel picks the port, and a wrong port is otherwise
	// indistinguishable from a healthy start.
	slog.Info("server started", "addr", ln.Addr().String())

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server exited unexpectedly", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	stop()

	// Long enough for an in-flight quarterly-review send (up to 90s). Shutdown
	// returns as soon as connections are idle, so normal deploys are not slower.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}
