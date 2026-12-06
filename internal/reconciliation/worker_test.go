package reconciliation

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeDeliveryQueue struct {
	item              *DeliveryJob
	completed, failed int
	retry             bool
}

func (q *fakeDeliveryQueue) Claim(context.Context, time.Duration) (*DeliveryJob, error) {
	return q.item, nil
}
func (q *fakeDeliveryQueue) Complete(_ context.Context, _ DeliveryJob, _ string) error {
	q.completed++
	return nil
}
func (q *fakeDeliveryQueue) Fail(_ context.Context, _ DeliveryJob, _ error, retry bool) error {
	q.failed++
	q.retry = retry
	return nil
}

type fakeDeliverySender struct {
	id  string
	err error
}

func (s fakeDeliverySender) Send(context.Context, DeliveryJob) (string, error) { return s.id, s.err }
func TestDeliveryWorkerCompletesAcceptedDelivery(t *testing.T) {
	q := &fakeDeliveryQueue{item: &DeliveryJob{ID: "d1", Channel: ChannelWebhook, Address: "https://example.com/hook", AlertID: "a1", Severity: AlertCritical}}
	w := DeliveryWorker{Queue: q, Sender: fakeDeliverySender{id: "provider-1"}, Lease: time.Minute, MaxAttempts: 5}
	worked, err := w.RunOne(context.Background())
	if err != nil || !worked || q.completed != 1 || q.failed != 0 {
		t.Fatalf("worked=%v err=%v queue=%+v", worked, err, q)
	}
}
func TestDeliveryWorkerRetriesTemporaryFailure(t *testing.T) {
	q := &fakeDeliveryQueue{item: &DeliveryJob{ID: "d1", Attempts: 1, Channel: ChannelEmail}}
	w := DeliveryWorker{Queue: q, Sender: fakeDeliverySender{err: ErrDeliveryTemporary}, Lease: time.Minute, MaxAttempts: 5}
	worked, err := w.RunOne(context.Background())
	if err != nil || !worked || q.failed != 1 || !q.retry {
		t.Fatalf("worked=%v err=%v queue=%+v", worked, err, q)
	}
}
func TestDeliveryWorkerDeadLettersPermanentFailure(t *testing.T) {
	q := &fakeDeliveryQueue{item: &DeliveryJob{ID: "d1", Attempts: 1, Channel: ChannelEmail}}
	w := DeliveryWorker{Queue: q, Sender: fakeDeliverySender{err: errors.New("bad recipient")}, Lease: time.Minute, MaxAttempts: 5}
	worked, err := w.RunOne(context.Background())
	if err != nil || !worked || q.failed != 1 || q.retry {
		t.Fatalf("worked=%v err=%v queue=%+v", worked, err, q)
	}
}
func TestDeliveryWorkerNoWork(t *testing.T) {
	q := &fakeDeliveryQueue{}
	w := DeliveryWorker{Queue: q, Sender: fakeDeliverySender{}, Lease: time.Minute, MaxAttempts: 5}
	worked, err := w.RunOne(context.Background())
	if err != nil || worked {
		t.Fatalf("worked=%v err=%v", worked, err)
	}
}

func TestDeliveryWorkerRunStopsOnCancellation(t *testing.T) {
	q := &fakeDeliveryQueue{}
	w := DeliveryWorker{Queue: q, Sender: fakeDeliverySender{}, Lease: time.Minute, MaxAttempts: 5}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.Run(ctx, 2, 100*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
}
func TestDeliveryWorkerRunRejectsUnsafeConcurrency(t *testing.T) {
	w := DeliveryWorker{Queue: &fakeDeliveryQueue{}, Sender: fakeDeliverySender{}}
	if err := w.Run(context.Background(), 17, time.Second, nil); err == nil {
		t.Fatal("expected concurrency validation")
	}
}
