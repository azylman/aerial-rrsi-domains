package parser

import "testing"

func TestParseCoverageExtra(t *testing.T) {
	tests := []struct {
		name  string
		mode  string
		in    string
		setup func()
		want  int
	}{
		{name: "empty", mode: "empty", in: "", setup: func() {}, want: 0},
		{name: "multi", mode: "multi", in: "a,b", setup: func() {}, want: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != nil {
				tc.setup()
			}
			switch tc.mode {
			case "empty":
				if got := Parse(tc.in); len(got) != tc.want {
					t.Fatalf("got %d, want %d", len(got), tc.want)
				}
			case "multi":
				if got := Parse(tc.in); len(got) != tc.want {
					t.Fatalf("got %d, want %d", len(got), tc.want)
				}
			}
		})
	}
}
