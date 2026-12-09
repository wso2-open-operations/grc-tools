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

package handler

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/auth"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/csvexport"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

const (
	// exportPageSize is the rows fetched per page while walking a full export.
	exportPageSize = 200
	// exportMaxRows bounds one export. Hitting it fails the request rather than
	// handing back a file that silently stops short of what was asked for.
	exportMaxRows = 50000
	// exportWriteTimeout replaces the server-wide write deadline for one export,
	// which can legitimately take longer than an ordinary request.
	exportWriteTimeout = 5 * time.Minute
	// exportDetailConcurrency bounds the per-risk detail lookups in flight at once.
	exportDetailConcurrency = 8
)

// handleExportRisks serves GET /api/v1/risks/export.
//
// It takes the same filter query params as handleListRisks, applies the same
// caller scoping, and returns every matching risk as CSV instead of one page.
// limit and offset are ignored.
func (d *Deps) handleExportRisks(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireCallerUUID(w, r); !ok {
		return
	}
	// The export is limited to Compliance (RISK_VIEW_ALL_RISKS, held only by
	// grc-platform-risk-compliance-admin and grc-platform-risk-compliance-team
	// among the seeded roles) and Risk Assigners (RISK_CREATE). Both checks are
	// unscoped (they pass for a holder at any scope), so the gate alone says
	// nothing about WHICH risks a caller may export.
	//
	// A caller who passes only through RISK_CREATE is therefore narrowed below
	// to the registers where they hold RISK_CREATE, whatever else they hold:
	// buildListFilter scopes by RISK_VIEW_RISKS, so without this a caller with
	// a GLOBAL view role plus a register-scoped assigner grant would export
	// every risk. Everyone else gets what they see in the list.
	if !auth.RequireAnyPrivilege(r.Context(), w, privilege.ViewAllRisks, privilege.CreateRisk) {
		return
	}
	filter, empty, ok := d.buildListFilter(w, r)
	if !ok {
		return
	}
	if !auth.HasPrivilege(r.Context(), privilege.ViewAllRisks) &&
		!auth.HasGlobalPrivilege(r.Context(), privilege.CreateRisk) {
		// Replace, not intersect, the list scoping: it also admits risks routed
		// to the caller's teams, risks they lead an escalation on, and teams
		// they hold unrelated grants on, none of which RISK_CREATE covers.
		registerIDs := callerGrants(r.Context()).RegisterScopeIDsFor(privilege.CreateRisk)
		if len(registerIDs) == 0 {
			empty = true // fail closed: header-only file, never an unscoped one
		}
		filter.ScopeSourceRegisterIDs = registerIDs
		filter.ScopeAssignmentTeamIDs = nil
		filter.EscalationLeadUUID = ""
	}
	filter.Limit = exportPageSize
	filter.Offset = 0

	// The first page is fetched before anything is written so a failure here can
	// still be a proper error response. Later failures can only abort the stream.
	var page *model.RiskListPage
	if empty {
		page = &model.RiskListPage{Items: []*model.RiskListItem{}}
	} else {
		var err error
		if page, err = d.Risk.List(r.Context(), filter); err != nil {
			response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
			return
		}
		if page.Total > exportMaxRows {
			response.WriteError(w, http.StatusUnprocessableEntity,
				"too many risks to export at once; narrow the filters and try again")
			return
		}
	}

	// The list rows are small, so every page is collected up front. That lets the
	// export group risks by register template, each template having its own
	// columns, before the heavier per-risk detail is fetched and streamed.
	items := page.Items
	for len(items) < page.Total && len(page.Items) > 0 {
		filter.Offset += len(page.Items)
		var err error
		if page, err = d.Risk.List(r.Context(), filter); err != nil {
			response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
			return
		}
		items = append(items, page.Items...)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return templateRank(items[i].RegisterTemplate) < templateRank(items[j].RegisterTemplate)
	})

	// The first chunk's details are loaded before the response starts: Begin
	// commits the 200 status, so a failure after it could no longer be reported
	// as an error. Later chunks can only abort the stream.
	var firstDetails []*model.RiskDetail
	if len(items) > 0 {
		var err error
		firstDetails, err = d.loadExportDetails(r.Context(), items[:min(exportPageSize, len(items))])
		if err != nil {
			response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
			return
		}
	}

	fileName := "risk-report-" + time.Now().UTC().Format("2006-01-02") + ".csv"
	cw := csvexport.Begin(w, fileName, exportWriteTimeout)
	flusher, _ := w.(http.Flusher)

	layout := exportLayoutFor("")
	wroteBlock := false
	now := time.Now().UTC()
	for lo := 0; lo < len(items); lo += exportPageSize {
		chunk := items[lo:min(lo+exportPageSize, len(items))]
		details := firstDetails
		if lo > 0 {
			var err error
			details, err = d.loadExportDetails(r.Context(), chunk)
			if err != nil {
				// Headers are gone; all that's left is to cut the stream short
				// and say so in the log.
				slog.ErrorContext(r.Context(), "risk export aborted mid-stream", "offset", lo, "error", err)
				return
			}
		}
		for i, it := range chunk {
			l := exportLayoutFor(it.RegisterTemplate)
			if !wroteBlock || l.name != layout.name {
				if wroteBlock {
					_ = cw.Write(nil) // blank line between template blocks
				}
				layout = l
				_ = cw.Write(layout.header)
				wroteBlock = true
			}
			_ = cw.Write(layout.record(details[i], now))
		}
		cw.Flush()
		if flusher != nil {
			flusher.Flush()
		}
	}
	if !wroteBlock {
		// Nothing matched: still hand back a header so the file isn't empty.
		_ = cw.Write(layout.header)
		cw.Flush()
	}
}

// loadExportDetails fetches the full risk behind each list row — the list lacks
// most of what a register's columns need — with a few lookups in flight at once,
// then resolves every person's name in one directory batch.
func (d *Deps) loadExportDetails(ctx context.Context, items []*model.RiskListItem) ([]*model.RiskDetail, error) {
	out := make([]*model.RiskDetail, len(items))
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	sem := make(chan struct{}, exportDetailConcurrency)
	for i, it := range items {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			detail, err := d.Risk.GetByID(ctx, it.ID)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
			if detail == nil {
				detail = detailFromListItem(it)
			}
			out[i] = detail
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	d.enrichDetails(ctx, out)
	return out, nil
}
