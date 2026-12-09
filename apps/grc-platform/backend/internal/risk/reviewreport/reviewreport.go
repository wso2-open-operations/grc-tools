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

// Package reviewreport builds the Excel file attached to the quarterly risk
// review email: one row per risk reassessed in the quarter.
package reviewreport

import (
	"bytes"
	"fmt"

	"github.com/xuri/excelize/v2"
)

// ContentType is the MIME type of the produced file.
const ContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// Row is one risk in the report, already rendered for display: names rather
// than ids, "9 (HIGH)" rather than a rating and a level. Resolving people is the
// caller's job, since only it can reach the directory.
type Row struct {
	RiskCode           string
	Title              string
	Description        string
	ImpactDescription  string
	Owner              string
	Assigner           string
	ManagementApprover string
	PreviousResidual   string
	NewResidual        string
	// AssessedOn is the date the assessment was saved (YYYY-MM-DD).
	AssessedOn string
	// NextReassessment is the next due date entered in the Reassess dialog.
	NextReassessment string
	Progress         string
	AssessedBy       string
}

type column struct {
	header string
	width  float64
	wrap   bool
	value  func(Row) string
}

var columns = []column{
	{"Risk ID", 20, false, func(r Row) string { return r.RiskCode }},
	{"Title", 34, true, func(r Row) string { return r.Title }},
	{"Risk Description", 48, true, func(r Row) string { return r.Description }},
	{"Impact Description", 48, true, func(r Row) string { return r.ImpactDescription }},
	{"Risk Owner", 24, false, func(r Row) string { return r.Owner }},
	{"Risk Assigner", 24, false, func(r Row) string { return r.Assigner }},
	{"Management Approver", 24, false, func(r Row) string { return r.ManagementApprover }},
	{"Previous Residual Rating", 20, false, func(r Row) string { return r.PreviousResidual }},
	{"New Residual Rating", 20, false, func(r Row) string { return r.NewResidual }},
	{"Assessment Date", 16, false, func(r Row) string { return r.AssessedOn }},
	{"Next Reassessment Date", 22, false, func(r Row) string { return r.NextReassessment }},
	{"Progress Notes", 56, true, func(r Row) string { return r.Progress }},
	{"Assessed By", 24, false, func(r Row) string { return r.AssessedBy }},
}

// Build returns the .xlsx bytes for rows, on a sheet named sheet (at most 31
// characters — Excel's limit).
//
// Every value is written with SetCellStr, so it is stored as TEXT. That is what
// makes a title or note that starts with "=", "+", "-" or "@" harmless: Excel
// shows it literally instead of evaluating it. (The CSV exports need an
// apostrophe prefix for that; an xlsx string cell does not.) Progress notes and
// both descriptions are free text, so this matters.
func Build(sheet string, rows []Row) ([]byte, error) {
	if len(sheet) > 31 {
		sheet = sheet[:31]
	}
	f := excelize.NewFile()
	defer f.Close()
	def := f.GetSheetName(0)
	if err := f.SetSheetName(def, sheet); err != nil {
		return nil, fmt.Errorf("reviewreport: name sheet: %w", err)
	}

	header, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1F2937"}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
	})
	if err != nil {
		return nil, fmt.Errorf("reviewreport: header style: %w", err)
	}
	body, err := f.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{Vertical: "top"}})
	if err != nil {
		return nil, fmt.Errorf("reviewreport: body style: %w", err)
	}
	wrap, err := f.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{Vertical: "top", WrapText: true}})
	if err != nil {
		return nil, fmt.Errorf("reviewreport: wrap style: %w", err)
	}

	for i, c := range columns {
		name, err := excelize.ColumnNumberToName(i + 1)
		if err != nil {
			return nil, err
		}
		if err := f.SetColWidth(sheet, name, name, c.width); err != nil {
			return nil, err
		}
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellStr(sheet, cell, c.header); err != nil {
			return nil, err
		}
		if err := f.SetCellStyle(sheet, cell, cell, header); err != nil {
			return nil, err
		}
	}
	for ri, r := range rows {
		for ci, c := range columns {
			cell, _ := excelize.CoordinatesToCellName(ci+1, ri+2)
			if err := f.SetCellStr(sheet, cell, c.value(r)); err != nil {
				return nil, err
			}
			style := body
			if c.wrap {
				style = wrap
			}
			if err := f.SetCellStyle(sheet, cell, cell, style); err != nil {
				return nil, err
			}
		}
	}

	// Header stays visible while scrolling, and every column filters.
	if err := f.SetPanes(sheet, &excelize.Panes{
		Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
	}); err != nil {
		return nil, err
	}
	last, _ := excelize.CoordinatesToCellName(len(columns), len(rows)+1)
	if err := f.AutoFilter(sheet, "A1:"+last, nil); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, fmt.Errorf("reviewreport: write: %w", err)
	}
	return buf.Bytes(), nil
}
