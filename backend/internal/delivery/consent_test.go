package delivery

import (
	"context"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// Consent is read at the claim. Withdrawn before it: the row is skipped and
// no call is made. Withdrawn after it: the message goes.
func TestConsentIsReadAtTheClaim(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)

	exec(t, conn, "update channel_consents set allowed = false where channel = 'sms'")
	if c := claim(t, conn, ids[0], 1, t0); c.Outcome != Closed || c.Token != "" {
		t.Fatalf("a claim after consent was withdrawn: %+v, want closed", c)
	}
	r := read(t, conn, ids[0])
	if r.state != Skipped || r.finished == nil || !r.finished.Equal(t0) || r.token != nil || r.attempts != 0 {
		t.Errorf("the row after consent was withdrawn: %+v", r)
	}
	if why(r) != NoConsent {
		t.Errorf("why the row was skipped: %q, want %s", why(r), NoConsent)
	}
	if c := claim(t, conn, ids[0], 1, t0); c.Outcome != Stale {
		t.Errorf("a claim of a skipped row: %s, want stale", c.Outcome)
	}

	// The e-mail is claimed first, and consent goes afterwards.
	c, err := ClaimDelivery(context.Background(), conn, Message{DeliveryID: ids[1], Channel: broker.Email, AttemptNo: 1}, t0)
	if err != nil || c.Outcome != Claimed {
		t.Fatalf("the claim of the e-mail: %+v, %v", c, err)
	}
	exec(t, conn, "delete from channel_consents where channel = 'email'")
	if !finish(t, conn, ids[1], c.Token, Result{Kind: Accepted}, t0) {
		t.Error("the result of a call that was claimed before consent went was not written")
	}
	if r := read(t, conn, ids[1]); r.state != Sent {
		t.Errorf("the e-mail is %s, want sent", r.state)
	}
}

// Consent comes before the pause: a customer who withdrew consent is skipped
// now, not when the channel opens again.
func TestConsentComesBeforeThePause(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	if err := PauseChannel(context.Background(), conn, broker.SMS, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	exec(t, conn, "update channel_consents set allowed = false where channel = 'sms'")
	if c := claim(t, conn, ids[0], 1, t0); c.Outcome != Closed {
		t.Errorf("a claim without consent on a paused channel: %s, want closed", c.Outcome)
	}
}

// Consent goes between two attempts. The row waits for its repeat, one call
// is made already, and the claim of the repeat skips it: no second call,
// and the row keeps what the first call left, its count and its mark.
func TestConsentWithdrawnBeforeARepeat(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	fail(t, conn, id, 1, Result{Kind: Unknown, Error: "timeout"})
	exec(t, conn, "update channel_consents set allowed = false where channel = 'sms'")
	due := read(t, conn, id).due
	if c := claim(t, conn, id, 2, due); c.Outcome != Closed {
		t.Fatalf("the claim of the repeat: %+v, want closed", c)
	}
	r := read(t, conn, id)
	if r.state != Skipped || r.attempts != 1 || !r.maybe || why(r) != NoConsent || r.finished == nil || !r.finished.Equal(due) {
		t.Errorf("the row: %+v, last error %q; want skipped, with the one call and its mark kept", r, why(r))
	}
}

// The customer has another number now, and consent for the old one is still
// there. The row is skipped, and it does not say that consent was withdrawn.
func TestAnAddressThatIsNoLongerTheCustomers(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)
	exec(t, conn, "update customers set phone = '905321110009' where id = 1")
	exec(t, conn, "update customers set email = null where id = 1")
	for i, channel := range []string{broker.SMS, broker.Email} {
		c, err := ClaimDelivery(context.Background(), conn, Message{DeliveryID: ids[i], Channel: channel, AttemptNo: 1}, t0)
		if err != nil || c.Outcome != Closed {
			t.Fatalf("%s: the claim is %+v, %v; want closed", channel, c, err)
		}
		r := read(t, conn, ids[i])
		if r.state != Skipped || why(r) != AddressChanged {
			t.Errorf("%s: the row is %s with the last error %q; want skipped with %s", channel, r.state, why(r), AddressChanged)
		}
	}
}
