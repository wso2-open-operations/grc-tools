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

package reviewreport

import (
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"
)

func open(t *testing.T, b []byte) *excelize.File {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("output is not a readable xlsx: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestBuild_HeaderAndRows(t *testing.T) {
	b, err := Build("Q4 2026 Review", []Row{
		{RiskCode: "2026-ASG-Q1-001", Title: "Open S3 bucket", Description: "d", ImpactDescription: "i",
			Owner: "Owen", Assigner: "Asha", ManagementApprover: "Mia", PreviousResidual: "9 (HIGH)",
			NewResidual: "4 (MEDIUM)", AssessedOn: "2026-11-03", NextReassessment: "2027-03-01", Progress: "mitigated", AssessedBy: "Asha"},
		{RiskCode: "2026-ASG-Q2-004", Title: "Old lib", PreviousResidual: "—", NewResidual: "2 (LOW)"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := open(t, b)
	if f.GetSheetName(0) != "Q4 2026 Review" {
		t.Fatalf("sheet = %q", f.GetSheetName(0))
	}
	rows, err := f.GetRows("Q4 2026 Review")
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows=%d err=%v, want header + 2", len(rows), err)
	}
	wantHeader := []string{"Risk ID", "Title", "Risk Description", "Impact Description", "Risk Owner", "Risk Assigner",
		"Management Approver", "Previous Residual Rating", "New Residual Rating", "Assessment Date",
		"Next Reassessment Date", "Progress Notes", "Assessed By"}
	for i, h := range wantHeader {
		if rows[0][i] != h {
			t.Errorf("header[%d] = %q, want %q", i, rows[0][i], h)
		}
	}
	if rows[1][0] != "2026-ASG-Q1-001" || rows[1][7] != "9 (HIGH)" || rows[1][8] != "4 (MEDIUM)" || rows[1][10] != "2027-03-01" {
		t.Fatalf("row 1 = %v", rows[1])
	}
}

// Free text beginning with a formula trigger must come back as that text and
// must NOT be stored as a formula Excel would evaluate.
func TestBuild_FormulaLookingTextStaysText(t *testing.T) {
	payloads := []string{`=HYPERLINK("http://evil","x")`, `+1+1`, `-2+3`, `@SUM(A1)`, "=1+1"}
	rows := make([]Row, 0, len(payloads))
	for _, p := range payloads {
		rows = append(rows, Row{RiskCode: "R", Title: p, Progress: p, Description: p})
	}
	b, err := Build("S", rows)
	if err != nil {
		t.Fatal(err)
	}
	f := open(t, b)
	for i, p := range payloads {
		for _, col := range []string{"B", "C", "L"} {
			cell := col + string(rune('2'+i))
			got, _ := f.GetCellValue("S", cell)
			if got != p {
				t.Errorf("%s = %q, want the literal %q", cell, got, p)
			}
			if formula, _ := f.GetCellFormula("S", cell); formula != "" {
				t.Errorf("%s stored as formula %q", cell, formula)
			}
			if typ, _ := f.GetCellType("S", cell); typ == excelize.CellTypeFormula {
				t.Errorf("%s has formula cell type", cell)
			}
		}
	}
}

func TestBuild_NoRowsIsStillAWorkbook(t *testing.T) {
	b, err := Build("S", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := open(t, b).GetRows("S")
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want header only", len(rows))
	}
}

func TestBuild_LongSheetNameIsTruncated(t *testing.T) {
	b, err := Build("0123456789012345678901234567890123456789", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(open(t, b).GetSheetName(0)); got != 31 {
		t.Fatalf("sheet name length = %d, want 31", got)
	}
}
