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

package model

import (
	"testing"
	"time"
)

func d(y int, m time.Month, day, h int) time.Time { return time.Date(y, m, day, h, 0, 0, 0, time.UTC) }

func TestReviewQuarterAt(t *testing.T) {
	cases := []struct {
		at   time.Time
		want ReviewQuarter
	}{
		{d(2026, time.January, 1, 0), ReviewQuarter{2026, 1}},
		{d(2026, time.March, 31, 23), ReviewQuarter{2026, 1}},
		{d(2026, time.April, 1, 0), ReviewQuarter{2026, 2}},
		{d(2026, time.September, 30, 23), ReviewQuarter{2026, 3}},
		{d(2026, time.October, 1, 0), ReviewQuarter{2026, 4}},
		{d(2026, time.December, 31, 23), ReviewQuarter{2026, 4}},
	}
	for _, c := range cases {
		if got := ReviewQuarterAt(c.at); got != c.want {
			t.Errorf("ReviewQuarterAt(%v) = %v, want %v", c.at, got, c.want)
		}
	}
}

// A local-zone time is converted to UTC first, so a replica in another zone
// still places the instant in the same quarter.
func TestReviewQuarterAt_UsesUTC(t *testing.T) {
	plusFive := time.FixedZone("x", 5*3600)
	// 2026-04-01 02:00 +05:00 is 2026-03-31 21:00 UTC: still Q1.
	if got := ReviewQuarterAt(time.Date(2026, 4, 1, 2, 0, 0, 0, plusFive)); got != (ReviewQuarter{2026, 1}) {
		t.Fatalf("got %v, want Q1 2026", got)
	}
}

func TestReviewQuarterBoundsAndRollover(t *testing.T) {
	q4 := ReviewQuarter{2026, 4}
	if !q4.Start().Equal(d(2026, time.October, 1, 0)) {
		t.Errorf("start = %v", q4.Start())
	}
	if !q4.EndExclusive().Equal(d(2027, time.January, 1, 0)) {
		t.Errorf("end = %v", q4.EndExclusive())
	}
	if got := q4.Next(); got != (ReviewQuarter{2027, 1}) {
		t.Errorf("next = %v, want Q1 2027", got)
	}
	if got := (ReviewQuarter{2027, 1}).Previous(); got != q4 {
		t.Errorf("previous of Q1 2027 = %v, want Q4 2026", got)
	}
	if got := (ReviewQuarter{2026, 3}).Previous(); got != (ReviewQuarter{2026, 2}) {
		t.Errorf("previous of Q3 = %v", got)
	}
}

// The window opens on the quarter's first instant and closes ReviewGraceDays
// whole days after it ends — both edges exact.
func TestReviewQuarterWindow(t *testing.T) {
	q4 := ReviewQuarter{2026, 4}
	cases := []struct {
		name string
		now  time.Time
		open bool
	}{
		{"one second before it starts", q4.Start().Add(-time.Second), false},
		{"first instant", q4.Start(), true},
		{"last second of the quarter", q4.EndExclusive().Add(-time.Second), true},
		{"first second after the quarter", q4.EndExclusive(), true},
		{"last second of the grace period", q4.CompletionDeadline().Add(-time.Second), true},
		{"deadline instant", q4.CompletionDeadline(), false},
		{"months later", d(2027, time.March, 1, 0), false},
	}
	for _, c := range cases {
		if got := q4.WindowOpenAt(c.now); got != c.open {
			t.Errorf("%s: WindowOpenAt = %v, want %v", c.name, got, c.open)
		}
	}
	if got := q4.CompletionDeadline(); !got.Equal(d(2027, time.January, 15, 0)) {
		t.Errorf("deadline = %v, want 2027-01-15", got)
	}
	if got := q4.LastCompletionDate(); got != "2027-01-14" {
		t.Errorf("last completion date = %s, want 2027-01-14", got)
	}
}

func TestReviewStateFor(t *testing.T) {
	q := ReviewQuarter{2026, 4}
	open, closed := d(2026, time.December, 8, 0), d(2027, time.February, 1, 0)
	cases := []struct {
		name       string
		now        time.Time
		completed  bool
		reassessed int
		want       string
	}{
		{"open, risks, not completed", open, false, 3, ReviewStateAvailable},
		{"open, zero reassessed", open, false, 0, ReviewStateBlocked},
		{"completed beats everything", open, true, 0, ReviewStateCompleted},
		{"completed stays completed after the window", closed, true, 3, ReviewStateCompleted},
		{"closed and never completed", closed, false, 3, ReviewStateMissed},
		{"closed, zero reassessed, never completed", closed, false, 0, ReviewStateMissed},
		{"before the quarter starts", d(2026, time.September, 30, 0), false, 3, ReviewStateMissed},
	}
	for _, c := range cases {
		if got := ReviewStateFor(q, c.now, c.completed, c.reassessed); got != c.want {
			t.Errorf("%s: = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestParseReviewQuarter(t *testing.T) {
	if q, err := ParseReviewQuarter(2026, "Q3"); err != nil || q != (ReviewQuarter{2026, 3}) {
		t.Fatalf("got %v %v", q, err)
	}
	for _, bad := range []string{"", "Q0", "Q5", "q1", "Q", "Q12", "4"} {
		if _, err := ParseReviewQuarter(2026, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := ParseReviewQuarter(1999, "Q1"); err == nil {
		t.Error("year 1999 accepted")
	}
}
