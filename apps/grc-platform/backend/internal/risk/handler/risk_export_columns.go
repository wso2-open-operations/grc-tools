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
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/csvexport"
)

// The report's columns follow the "Risk Register Template - For platform Dev"
// sheets: one layout for Standard (and Aggregated) registers, one for Managed
// Services. A register's template decides which one its risks are written in.

const (
	layoutStandard = "STANDARD"
	layoutManaged  = "MANAGED_SERVICES"
)

type exportLayout struct {
	name   string
	header []string
	record func(d *model.RiskDetail, now time.Time) []string
}

var standardExportHeader = []string{
	"Risk Code", "Risk Description/Title", "Risk Category", "Source Register",
	"Security Compliance Reference", "Risk Identified/Reported Date", "Risk Owner",
	"Impact Description", "Likelihood (Gross Risk)", "Impact (Gross Risk)",
	"Gross Risk Rating", "Risk Treatment Strategy", "Action Steps/Plan",
	"Likelihood (Residual Risk)", "Impact (Residual Risk)", "Residual Risk Rating",
	"Risk Level", "Assignment/Action Plan owner", "Progress", "Implementation Date",
	"Reassessment Date", "Status", "Management Approval", "GT Issue URL/Email Subject",
	"Remarks", "Age of the Risk", "Over Due",
}

var managedExportHeader = []string{
	"Risk Code", "Risk Title", "Risk Category", "Customer name", "Product",
	"Risk Source", "Deployment Type", "Environment", "Risk Identified Date",
	"Risk Identified By (Name/ Section)", "Impact Description", "Impact",
	"Probability", "Risk Value", "Risk Owner", "Risk Treatment Strategy",
	"Action Steps", "Assignment", "Implementation Date", "Reassessment Date",
	"Current Progress", "Revised Impact", "Revised Probability",
	"Residual Risk Value", "Approved by (Name/Section)", "Status",
	"SN Ticket/ Email/ GIT Issue URL", "Remarks",
}

// exportLayoutFor picks the layout for a register template. Aggregated registers
// have no sheet of their own and use the Standard one; so does an unknown or
// empty template.
func exportLayoutFor(template string) exportLayout {
	if template == layoutManaged {
		return exportLayout{layoutManaged, managedExportHeader, managedExportRecord}
	}
	return exportLayout{layoutStandard, standardExportHeader, standardExportRecord}
}

// templateRank orders the template blocks of a mixed export: Standard first.
func templateRank(template string) int {
	if template == layoutManaged {
		return 1
	}
	return 0
}

func standardExportRecord(d *model.RiskDetail, now time.Time) []string {
	gross, res := scoreCells(d)
	return []string{
		csvexport.SafeCell(d.RiskCode),
		csvexport.SafeCell(titleAndDescription(d)),
		csvexport.SafeCell(strings.Join(categoryNames(d), "; ")),
		csvexport.SafeCell(d.SourceRegisterName),
		csvexport.SafeCell(strings.Join(complianceNames(d), "; ")),
		csvexport.Date(csvexport.Deref(d.RiskIdentifiedDate)),
		csvexport.SafeCell(d.OwnerName),
		csvexport.SafeCell(csvexport.Deref(d.ImpactDescription)),
		gross.likelihood, gross.impact, gross.rating,
		csvexport.SafeCell(csvexport.Deref(d.TreatmentStrategy)),
		csvexport.SafeCell(actionSteps(d)),
		res.likelihood, res.impact, res.rating, res.level,
		csvexport.SafeCell(d.ActionOwnerName),
		csvexport.SafeCell(csvexport.Deref(d.Progress)),
		csvexport.Date(csvexport.Deref(d.ImplementationDate)),
		csvexport.Date(csvexport.Deref(d.ReassessmentDate)),
		d.WorkflowStatus,
		csvexport.SafeCell(d.ManagementApproverName),
		csvexport.SafeCell(trackerRef(d)),
		csvexport.SafeCell(csvexport.Deref(d.Remarks)),
		riskAgeDays(d, now),
		overdue(d, now),
	}
}

func managedExportRecord(d *model.RiskDetail, now time.Time) []string {
	gross, res := scoreCells(d)
	customer, deployment := "", ""
	if d.Customer != nil {
		customer = d.Customer.Name
	}
	if d.DeploymentType != nil {
		deployment = d.DeploymentType.Name
	}
	products := make([]string, 0, len(d.Products))
	for _, p := range d.Products {
		products = append(products, p.Name)
	}
	return []string{
		csvexport.SafeCell(d.RiskCode),
		csvexport.SafeCell(d.RiskTitle),
		csvexport.SafeCell(strings.Join(categoryNames(d), "; ")),
		csvexport.SafeCell(customer),
		csvexport.SafeCell(strings.Join(products, "; ")),
		csvexport.SafeCell(d.SourceRegisterName),
		csvexport.SafeCell(deployment),
		csvexport.SafeCell(strings.Join(d.Environments, "; ")),
		csvexport.Date(csvexport.Deref(d.RiskIdentifiedDate)),
		csvexport.SafeCell(csvexport.Deref(d.IdentifiedByName)),
		csvexport.SafeCell(csvexport.Deref(d.ImpactDescription)),
		gross.impact, gross.likelihood, gross.rating,
		csvexport.SafeCell(d.OwnerName),
		csvexport.SafeCell(csvexport.Deref(d.TreatmentStrategy)),
		csvexport.SafeCell(actionSteps(d)),
		csvexport.SafeCell(d.ActionOwnerName),
		csvexport.Date(csvexport.Deref(d.ImplementationDate)),
		csvexport.Date(csvexport.Deref(d.ReassessmentDate)),
		csvexport.SafeCell(csvexport.Deref(d.Progress)),
		res.impact, res.likelihood, res.rating,
		csvexport.SafeCell(d.ManagementApproverName),
		d.WorkflowStatus,
		csvexport.SafeCell(trackerRef(d)),
		csvexport.SafeCell(csvexport.Deref(d.Remarks)),
	}
}

type scoreText struct{ likelihood, impact, rating, level string }

func scoreText1(s *model.RiskScore) scoreText {
	if s == nil {
		return scoreText{}
	}
	return scoreText{strconv.Itoa(s.Likelihood), strconv.Itoa(s.Impact), strconv.Itoa(s.RiskRating), s.RiskLevel}
}

// scoreCells returns the risk's original (gross) and current (residual) scores.
// A risk never reassessed has no separate residual, so it shows its gross score.
func scoreCells(d *model.RiskDetail) (gross, residual scoreText) {
	gross = scoreText1(d.GrossScore)
	residual = scoreText1(d.EffectiveScore)
	if d.EffectiveScore == nil {
		residual = gross
	}
	return gross, residual
}

func titleAndDescription(d *model.RiskDetail) string {
	if strings.TrimSpace(d.RiskDescription) == "" {
		return d.RiskTitle
	}
	return d.RiskTitle + " - " + d.RiskDescription
}

func categoryNames(d *model.RiskDetail) []string {
	out := make([]string, 0, len(d.RiskCategories))
	for _, c := range d.RiskCategories {
		out = append(out, c.Name)
	}
	return out
}

func complianceNames(d *model.RiskDetail) []string {
	out := make([]string, 0, len(d.ComplianceReferences))
	for _, c := range d.ComplianceReferences {
		out = append(out, c.Name)
	}
	return out
}

// actionSteps numbers the action plan's steps, one per line within the cell.
func actionSteps(d *model.RiskDetail) string {
	if d.ActionPlan == nil {
		return ""
	}
	var lines []string
	for _, s := range d.ActionPlan.Steps {
		if desc := strings.TrimSpace(csvexport.Deref(s.Description)); desc != "" {
			lines = append(lines, fmt.Sprintf("%d. %s", len(lines)+1, desc))
		}
	}
	return strings.Join(lines, "\n")
}

// trackerRef is the issue URL and/or email subject the risk is tracked under.
func trackerRef(d *model.RiskDetail) string {
	var parts []string
	for _, p := range []*string{d.GitIssueURL, d.EmailSubject} {
		if v := strings.TrimSpace(csvexport.Deref(p)); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " | ")
}

func isFinished(d *model.RiskDetail) bool {
	return d.WorkflowStatus == model.StatusClosed || d.WorkflowStatus == model.StatusCancelled
}

// riskAgeDays is whole days from when the risk was identified (or, failing that,
// created) until now. Blank for a finished risk: its end date isn't recorded
// here, so any figure would keep growing after the risk was closed.
func riskAgeDays(d *model.RiskDetail, now time.Time) string {
	if isFinished(d) {
		return ""
	}
	start := csvexport.Date(csvexport.Deref(d.RiskIdentifiedDate))
	if start == "" {
		start = csvexport.Date(d.CreatedAt)
	}
	t, err := time.Parse("2006-01-02", start)
	if err != nil || t.After(now) {
		return ""
	}
	return strconv.Itoa(int(now.Sub(t).Hours() / 24))
}

// overdue is Yes when the implementation date has passed and the risk is not
// finished.
func overdue(d *model.RiskDetail, now time.Time) string {
	if isFinished(d) {
		return "No"
	}
	due, err := time.Parse("2006-01-02", csvexport.Date(csvexport.Deref(d.ImplementationDate)))
	if err != nil {
		return "No"
	}
	if due.Before(now.Truncate(24 * time.Hour)) {
		return "Yes"
	}
	return "No"
}

// detailFromListItem is the fallback for a list row whose detail can't be
// loaded: it carries what the list knows, so the row is still written.
func detailFromListItem(it *model.RiskListItem) *model.RiskDetail {
	return &model.RiskDetail{
		ID: it.ID, RiskCode: it.RiskCode, RiskTitle: it.RiskTitle,
		SourceRegisterName: it.SourceRegisterName, OwnerName: it.OwnerName,
		AssignerName: it.AssignerName, WorkflowStatus: it.WorkflowStatus,
		TreatmentStrategy: it.TreatmentStrategy, ImplementationDate: it.ImplementationDate,
		CreatedAt: it.CreatedAt,
	}
}
