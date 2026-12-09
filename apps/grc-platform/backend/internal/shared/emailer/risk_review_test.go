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
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

func reviewInfo() RiskReviewInfo {
	return RiskReviewInfo{
		Register: "Asgardeo", Quarter: "Q4 2026", CompletedBy: "Dilini (d@wso2.com)",
		CompletedOn: "5 Jan 2027", RiskCount: 14, DetailURL: "https://one.example/security",
	}
}

// The attachment must reach the email-service as a JSON ARRAY OF INTEGERS —
// the only form its Ballerina byte[] binding accepts. encoding/json marshals
// []byte as a base64 STRING, so a regression to that type would make every
// review email fail with a 400; this pins the wire form, including a byte above
// 127 and a zero, which are what a naive conversion corrupts.
func TestSendRiskReviewCompleted_AttachmentIsIntegerArray(t *testing.T) {
	var got map[string]any
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		_, _ = w.Write([]byte(`{"message":"Email sent successfully"}`))
	})

	report := Attachment{Name: "review.xlsx", ContentType: "application/vnd.ms-excel", Data: []byte{80, 75, 3, 4, 0, 200, 255}}
	if err := c.SendRiskReviewCompleted(context.Background(), []string{" a@x.com ", "", "b@x.com"}, reviewInfo(), report); err != nil {
		t.Fatalf("send: %v", err)
	}

	atts, _ := got["attachments"].([]any)
	if len(atts) != 1 {
		t.Fatalf("attachments = %v, want exactly one", got["attachments"])
	}
	att := atts[0].(map[string]any)
	if att["contentName"] != "review.xlsx" || att["contentType"] != "application/vnd.ms-excel" {
		t.Fatalf("attachment metadata = %v", att)
	}
	arr, ok := att["attachment"].([]any)
	if !ok {
		t.Fatalf("attachment content is %T, want a JSON array of numbers (a base64 string is rejected by the service)", att["attachment"])
	}
	want := []float64{80, 75, 3, 4, 0, 200, 255}
	if len(arr) != len(want) {
		t.Fatalf("attachment has %d bytes, want %d", len(arr), len(want))
	}
	for i, v := range arr {
		if v.(float64) != want[i] {
			t.Fatalf("byte %d = %v, want %v", i, v, want[i])
		}
	}
	to, _ := got["to"].([]any)
	if len(to) != 2 || to[0] != "a@x.com" || to[1] != "b@x.com" {
		t.Fatalf("to = %v, want trimmed non-empty recipients", got["to"])
	}
	if !strings.Contains(got["subject"].(string), "Asgardeo") || !strings.Contains(got["subject"].(string), "Q4 2026") {
		t.Fatalf("subject = %v", got["subject"])
	}
}

// No recipients is an error, not a silent success: the caller has claimed a
// one-shot completion and must be told nothing went out.
func TestSendRiskReviewCompleted_NoRecipients(t *testing.T) {
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) { t.Error("send reached the service") })
	if err := c.SendRiskReviewCompleted(context.Background(), []string{"", "  "}, reviewInfo(), Attachment{}); err == nil {
		t.Fatal("want an error with no recipients")
	}
}

// Disabled notifications report success without any network call, so a
// disabled environment does not leave a claimed completion with no email.
func TestSendRiskReviewCompleted_Disabled(t *testing.T) {
	c := newDisabledClient(t)
	if err := c.SendRiskReviewCompleted(context.Background(), []string{"a@x.com"}, reviewInfo(), Attachment{}); err != nil {
		t.Fatalf("disabled send = %v, want nil", err)
	}
}

// A service-side refusal surfaces as an error so the caller can release the
// claim.
func TestSendRiskReviewCompleted_ServiceRefusal(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Attachment content type is not supported"}`))
	})
	if err := c.SendRiskReviewCompleted(context.Background(), []string{"a@x.com"}, reviewInfo(), Attachment{Name: "r.xlsx", ContentType: "x", Data: []byte{1}}); err == nil {
		t.Fatal("want an error on a 400")
	}
}

// The review email is attempted exactly once: a timed-out attempt may already
// have been accepted, and a retry would mail every recipient twice. The failure
// is reported as ErrNoResponse (outcome unknown), distinct from a refusal.
func TestSendRiskReviewCompleted_OnceOnlyAndFlagsUnknownOutcome(t *testing.T) {
	var calls int
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		dropConnection(t, w)
	})
	err := c.SendRiskReviewCompleted(context.Background(), []string{"a@x.com"}, reviewInfo(), Attachment{Name: "r.xlsx", ContentType: "x", Data: []byte{1}})
	if err == nil || !errors.Is(err, ErrNoResponse) {
		t.Fatalf("err = %v, want one wrapping ErrNoResponse", err)
	}
	if calls != 1 {
		t.Fatalf("service hit %d times, want exactly 1 (no retry)", calls)
	}
}

// A refusal is NOT an unknown outcome: nothing was sent.
func TestSendRiskReviewCompleted_RefusalIsNotUnknown(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"nope"}`))
	})
	err := c.SendRiskReviewCompleted(context.Background(), []string{"a@x.com"}, reviewInfo(), Attachment{Name: "r.xlsx", ContentType: "x", Data: []byte{1}})
	if err == nil || errors.Is(err, ErrNoResponse) {
		t.Fatalf("err = %v, want a refusal that does not wrap ErrNoResponse", err)
	}
}

// A connection that was refused never carried the request, so nothing was sent:
// that is a refusal (the claim is released), not an unknown outcome.
func TestSendRiskReviewCompleted_ConnectionRefusedIsARefusal(t *testing.T) {
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) {})
	// Point the send at a closed port; the token endpoint stays reachable.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.baseURL = "http://" + l.Addr().String()
	_ = l.Close()

	err = c.SendRiskReviewCompleted(context.Background(), []string{"a@x.com"}, reviewInfo(), Attachment{Name: "r.xlsx", ContentType: "x", Data: []byte{1}})
	if err == nil || errors.Is(err, ErrNoResponse) {
		t.Fatalf("err = %v, want a refusal that does not wrap ErrNoResponse", err)
	}
}

// A 502/504 means a gateway gave up waiting; the email-service may still finish
// the send, so the outcome is unknown and the claim must be kept.
func TestSendRiskReviewCompleted_GatewayTimeoutIsUnknown(t *testing.T) {
	for _, code := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		err := c.SendRiskReviewCompleted(context.Background(), []string{"a@x.com"}, reviewInfo(), Attachment{Name: "r.xlsx", ContentType: "x", Data: []byte{1}})
		if !errors.Is(err, ErrNoResponse) {
			t.Errorf("status %d: err = %v, want it to wrap ErrNoResponse", code, err)
		}
	}
}
