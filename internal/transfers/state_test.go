package transfers

import "testing"

func TestTransferStatusTransitions(t *testing.T) {
	tests := []struct {
		name string
		from string
		to   string
		want bool
	}{
		{name: "initiating to pending", from: StatusInitiating, to: StatusPending, want: true},
		{name: "initiating to unknown", from: StatusInitiating, to: StatusUnknown, want: true},
		{name: "initiating to applied", from: StatusInitiating, to: StatusApplied, want: true},
		{name: "initiating to rejected", from: StatusInitiating, to: StatusRejected, want: true},
		{name: "pending to unknown", from: StatusPending, to: StatusUnknown, want: true},
		{name: "pending to applied", from: StatusPending, to: StatusApplied, want: true},
		{name: "pending to rejected", from: StatusPending, to: StatusRejected, want: true},
		{name: "unknown to pending", from: StatusUnknown, to: StatusPending, want: true},
		{name: "unknown to applied", from: StatusUnknown, to: StatusApplied, want: true},
		{name: "unknown to rejected", from: StatusUnknown, to: StatusRejected, want: true},
		{name: "same state is allowed", from: StatusApplied, to: StatusApplied, want: true},
		{name: "applied cannot become rejected", from: StatusApplied, to: StatusRejected},
		{name: "applied cannot become unknown", from: StatusApplied, to: StatusUnknown},
		{name: "rejected cannot become applied", from: StatusRejected, to: StatusApplied},
		{name: "rejected cannot become pending", from: StatusRejected, to: StatusPending},
		{name: "pending cannot return to initiating", from: StatusPending, to: StatusInitiating},
		{name: "unknown cannot return to initiating", from: StatusUnknown, to: StatusInitiating},
		{name: "unknown status is rejected", from: "corrupt", to: StatusApplied},
		{name: "unknown target is rejected", from: StatusPending, to: "corrupt"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidStatusTransition(tt.from, tt.to); got != tt.want {
				t.Fatalf("ValidStatusTransition(%q, %q) = %t, want %t", tt.from, tt.to, got, tt.want)
			}
		})
	}
}
