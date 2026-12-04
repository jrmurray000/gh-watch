package main

import "testing"

func TestResolveListPercent(t *testing.T) {
	tests := []struct {
		name      string
		def       int
		listPct   int
		detailPct int
		want      int
		wantErr   bool
	}{
		{"neither set", 50, 0, 0, 50, false},
		{"only list set", 50, 35, 0, 35, false},
		{"only detail set", 50, 0, 65, 35, false},
		{"both sum to 100", 50, 40, 60, 40, false},
		{"both do not sum to 100", 50, 40, 40, 0, true},
		{"list below 20", 50, 10, 0, 0, true},
		{"detail above 80", 50, 0, 90, 0, true},
		{"negative flag", 50, -10, 0, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveListPercent(tc.def, tc.listPct, tc.detailPct)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (val=%d)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
