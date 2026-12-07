package worker

import "testing"

func TestWorkerCoverage(t *testing.T) {
	tests := []struct {
		name  string
		id    string
		setup func()
		want  bool
	}{
		{name: "empty", id: "", setup: func() {}, want: false},
		{name: "valid", id: "job-1", setup: func() {}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != nil {
				tc.setup()
			}
			if got := Process(tc.id); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
