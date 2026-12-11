package purchases

import (
	"math/big"
	"testing"
)

func TestCalculateRefundAllocationDistributesFeeAcrossPartialRefundsExactly(t *testing.T) {
	gross, fee := big.NewInt(10000), big.NewInt(267)
	firstFee, firstNet, err := calculateRefundAllocation(gross, fee, big.NewInt(0), big.NewInt(0), big.NewInt(6000))
	if err != nil || firstFee.String() != "160" || firstNet.String() != "5840" {
		t.Fatalf("first partial refund allocation mismatch: fee=%v net=%v err=%v", firstFee, firstNet, err)
	}
	secondFee, secondNet, err := calculateRefundAllocation(gross, fee, big.NewInt(6000), firstFee, big.NewInt(4000))
	if err != nil || secondFee.String() != "107" || secondNet.String() != "3893" {
		t.Fatalf("final partial refund must settle exact remaining fee: fee=%v net=%v err=%v", secondFee, secondNet, err)
	}
	if new(big.Int).Add(firstFee, secondFee).Cmp(fee) != 0 || new(big.Int).Add(firstNet, secondNet).Cmp(big.NewInt(9733)) != 0 {
		t.Fatal("cumulative refunds must exactly reverse the original fee and merchant proceeds")
	}
}

func TestCalculateRefundAllocationRejectsInvalidOrExcessAllocation(t *testing.T) {
	cases := []struct {
		name                                       string
		gross, fee, refunded, refundedFee, request *big.Int
	}{
		{"nil original", nil, big.NewInt(0), big.NewInt(0), big.NewInt(0), big.NewInt(1)},
		{"fee exceeds gross", big.NewInt(10), big.NewInt(10), big.NewInt(0), big.NewInt(0), big.NewInt(1)},
		{"prior refund exceeds gross", big.NewInt(10), big.NewInt(1), big.NewInt(11), big.NewInt(1), big.NewInt(1)},
		{"prior fee exceeds original", big.NewInt(10), big.NewInt(1), big.NewInt(1), big.NewInt(2), big.NewInt(1)},
		{"requested exceeds remaining", big.NewInt(10), big.NewInt(1), big.NewInt(9), big.NewInt(1), big.NewInt(2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := calculateRefundAllocation(tc.gross, tc.fee, tc.refunded, tc.refundedFee, tc.request); err == nil {
				t.Fatal("expected invalid allocation to be rejected")
			}
		})
	}
}

func TestCalculateRefundAllocationAllowsFeeOnlyFinalRefund(t *testing.T) {
	gross, fee := big.NewInt(10000), big.NewInt(9999)
	firstFee, firstNet, err := calculateRefundAllocation(gross, fee, big.NewInt(0), big.NewInt(0), big.NewInt(1))
	if err != nil || firstFee.String() != "0" || firstNet.String() != "1" {
		t.Fatalf("first refund should return the remaining merchant proceeds: fee=%v net=%v err=%v", firstFee, firstNet, err)
	}
	finalFee, finalNet, err := calculateRefundAllocation(gross, fee, big.NewInt(1), firstFee, big.NewInt(9999))
	if err != nil || finalFee.String() != "9999" || finalNet.Sign() != 0 {
		t.Fatalf("final refund should be funded entirely by the fee balance: fee=%v net=%v err=%v", finalFee, finalNet, err)
	}
	if new(big.Int).Add(firstFee, finalFee).Cmp(fee) != 0 || new(big.Int).Add(firstNet, finalNet).Cmp(big.NewInt(1)) != 0 {
		t.Fatal("partial refunds must conserve the original fee and merchant proceeds exactly")
	}
}
