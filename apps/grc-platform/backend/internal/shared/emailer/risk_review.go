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

package emailer

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"html/template"
	"log/slog"
	"strings"
	"time"
)

// RiskReviewInfo is what the quarterly review-completed email says.
type RiskReviewInfo struct {
	// Register is the register whose review was completed.
	Register string
	// Quarter is the reviewed quarter, e.g. "Q4 2026".
	Quarter string
	// CompletedBy is who clicked: "Display Name (email)".
	CompletedBy string
	// CompletedOn is the date it was completed, e.g. "5 Jan 2027".
	CompletedOn string
	// RiskCount is the number of reassessed risks in the attached report.
	RiskCount int
	// DetailURL backs the footer button: the register list.
	DetailURL string
}

// Table layout with inline styles for the same reason the other bodies are:
// many email clients drop stylesheets and modern layout.
var riskReviewBody = template.Must(template.New("riskReview").Parse(`<html>
` + responsiveHead + `<body style="margin:0; padding:0; background-color:#f4f5f7;">
<table class="em-outer" width="100%" cellpadding="0" cellspacing="0" border="0" style="background-color:#f4f5f7; padding:24px 12px;">
<tr><td align="center">
<table width="100%" cellpadding="0" cellspacing="0" border="0" style="width:100%; max-width:640px; background-color:#ffffff; border:1px solid #e1e4e8; border-radius:6px; font-family:Arial,Helvetica,sans-serif; font-size:14px; color:#1a1a1a;">

<tr><td class="em-pad" style="padding:20px 24px 8px 24px; font-size:15px; line-height:1.5;">The <b>{{.Quarter}}</b> risk review for the <b>{{.Register}}</b> register has been completed.</td></tr>

<tr><td class="em-pad" style="padding:8px 24px;">
<table width="100%" cellpadding="0" cellspacing="0" border="0" style="font-size:13px; border-collapse:collapse;">
<tr><td style="padding:6px 8px; color:#57606a; width:34%; border-bottom:1px solid #f0f0f0;">Completed by</td><td style="padding:6px 8px; border-bottom:1px solid #f0f0f0;">{{.CompletedBy}}</td></tr>
<tr><td style="padding:6px 8px; color:#57606a; border-bottom:1px solid #f0f0f0;">Completed on</td><td style="padding:6px 8px; border-bottom:1px solid #f0f0f0;">{{.CompletedOn}}</td></tr>
<tr><td style="padding:6px 8px; color:#57606a;">Risks reassessed</td><td style="padding:6px 8px;">{{.RiskCount}}</td></tr>
</table>
</td></tr>

<tr><td class="em-pad" style="padding:8px 24px 16px 24px; font-size:14px; line-height:1.5;">The attached Excel file lists every risk reassessed in the quarter.</td></tr>

{{if .DetailURL}}<tr><td class="em-pad" style="padding:4px 24px 24px 24px;">
<a href="{{.DetailURL}}" style="display:inline-block; padding:10px 20px; background-color:#ff7300; color:#ffffff; text-decoration:none; border-radius:4px; font-weight:bold; font-size:14px;">View in Risk Hub</a>
</td></tr>{{end}}

</table>
</td></tr>
</table>
</body>
</html>`))

// RiskReviewSubject is the subject for a register's quarterly review email. One
// per register and quarter, so a recipient's mail client keeps the thread.
func RiskReviewSubject(register, quarter string) string {
	return sanitizeSubject(fmt.Sprintf("[GRC Platform] Risk review completed - %s - %s", register, quarter))
}

// reviewSendTimeout bounds the one send. The report travels as a JSON array of
// integers, roughly three to four times its size, so the 10s default would time
// out a large one.
const reviewSendTimeout = 60 * time.Second

// SendRiskReviewCompleted emails the review-completed notice, with the report
// attached, to every address in to. Unlike the event notifications it must NOT
// be fire-and-forget: the caller has just claimed a one-shot completion and
// needs to know whether the send worked.
//
// It is attempted ONCE, never retried. A timed-out attempt may already have been
// accepted by the email-service, and a retry would mail every recipient twice.
// The error then wraps ErrNoResponse — outcome unknown — which callers must tell
// apart from a refusal (nothing sent).
//
// With notifications disabled it is a no-op that reports success, like the
// other sends, so a disabled environment does not strand a claimed row.
func (c *Client) SendRiskReviewCompleted(ctx context.Context, to []string, info RiskReviewInfo, report Attachment) error {
	if !c.enabled {
		slog.Info("emailer: notifications disabled, skipping risk review email")
		return nil
	}
	recipients := make([]string, 0, len(to))
	for _, a := range to {
		if a = strings.TrimSpace(a); a != "" {
			recipients = append(recipients, a)
		}
	}
	if len(recipients) == 0 {
		return fmt.Errorf("emailer: no recipients for the risk review email")
	}

	var body bytes.Buffer
	if err := riskReviewBody.Execute(&body, info); err != nil {
		return fmt.Errorf("emailer: render template: %w", err)
	}

	return c.deliverOnce(ctx, sendEmailRequest{
		To:          recipients,
		From:        c.from,
		Subject:     RiskReviewSubject(info.Register, info.Quarter),
		Template:    base64.StdEncoding.EncodeToString(body.Bytes()),
		Attachments: []emailAttachment{report.toWire()},
	}, reviewSendTimeout)
}
