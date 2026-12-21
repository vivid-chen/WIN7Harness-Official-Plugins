package core

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseScheduleWeeklyCNAndFormatWhen(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	cases := []struct {
		spec     string
		wantAt   string
		wantWhen string
	}{
		{"weekly fri 17:30", "fri 17:30", "每周五 17:30"},
		{"每周五 17:30", "fri 17:30", "每周五 17:30"},
		{"周五 09:15", "fri 09:15", "每周五 09:15"},
		{"每周一 09:00", "mon 09:00", "每周一 09:00"},
		{"daily 08:30", "08:30", "每天 08:30"},
		{"每天 08:30", "08:30", "每天 08:30"},
		{"30m", "", "每 30 分钟"},
	}
	for _, tc := range cases {
		s, err := ParseScheduleSpec(tc.spec, "生成周报", "D:\\proj", now)
		if err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.spec, err)
		}
		if s.DailyAt != tc.wantAt {
			t.Errorf("%s: DailyAt=%q, want %q", tc.spec, s.DailyAt, tc.wantAt)
		}
		if got := FormatScheduleWhen(*s); got != tc.wantWhen {
			t.Errorf("%s: FormatScheduleWhen=%q, want %q", tc.spec, got, tc.wantWhen)
		}
	}

	st := &ScheduleStore{Path: filepath.Join(t.TempDir(), "schedules.json")}
	s, err := st.AddWithOutput("每周五 17:30", "写周报", "D:\\proj", " reports ", now)
	if err != nil {
		t.Fatal(err)
	}
	if s.OutputDir != "reports" {
		t.Fatalf("OutputDir=%q, want reports", s.OutputDir)
	}
}
