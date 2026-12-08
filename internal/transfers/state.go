package transfers

import "errors"

var ErrInvalidStatusTransition = errors.New("invalid financial operation status transition")

// validStatusTransition keeps terminal ledger outcomes immutable while allowing
// ambiguous outcomes to be resolved by a later authoritative ledger lookup.
func ValidStatusTransition(from, to string) bool {
	if from == to {
		return from == StatusInitiating || from == StatusPending || from == StatusUnknown || from == StatusApplied || from == StatusRejected
	}
	switch from {
	case StatusInitiating:
		return to == StatusPending || to == StatusUnknown || to == StatusApplied || to == StatusRejected
	case StatusPending:
		return to == StatusUnknown || to == StatusApplied || to == StatusRejected
	case StatusUnknown:
		return to == StatusPending || to == StatusApplied || to == StatusRejected
	default:
		return false
	}
}
