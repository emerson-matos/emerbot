// Package wasession tracks WhatsApp's customer-service window. The webhook
// records when a phone last messaged the business; the scheduled notifier only
// sends free-form messages while the window is open. Records self-expire via a
// TTL shorter than WhatsApp's real 24h limit (see Window) so the daily job
// never fires near the boundary.
package wasession

import (
	"context"
	"time"
)

// Window is how long a session stays active after an inbound message. It is
// deliberately below WhatsApp's 24h limit (a safety margin for the daily
// notifier's timing and clock skew) and is also the DynamoDB TTL on each record.
const Window = 20 * time.Hour

// DedupWindow is how long a processed message ID is remembered so a redelivery
// (the queue's, or Meta's own retry behind it) is ignored. It comfortably
// exceeds both retry spans so a duplicate can never slip through after expiry.
const DedupWindow = 48 * time.Hour

// dedupKeyPrefix namespaces message-dedup items so their hash key can never
// collide with a phone number (which is all digits) in the shared table.
const dedupKeyPrefix = "MSGID#"

// linkKeyPrefix namespaces the items that tie a WhatsApp business-scoped user
// ID (BSUID) to the phone it was last seen with. Same reasoning as
// dedupKeyPrefix: a phone is all digits, so the prefix can never collide.
const linkKeyPrefix = "BSUID#"

// Store persists the "phone last messaged us" signal behind the 24h window,
// and the mark that says a message has been answered.
//
// It is the contract between the two implementations, not a dependency anyone
// takes: no consumer needs all of it, and each declares the slice it uses
// (notifier.WindowReader, app.SessionStore, waturn.ProcessedStore). Keeping it
// whole here is what makes the DynamoDB store and the in-memory one answer the
// same way; taking it as a parameter is what made an unrelated signature churn
// when the dedup half changed.
type Store interface {
	// RecordInbound marks that phone messaged us at `at`; the session is then
	// active until at+Window. The webhook passes the sender's phone, resolved
	// through PhoneForUserID when Meta omits it; only a sender whose number we
	// have never seen is recorded under the business-scoped user ID, which no
	// notifier recipient matches.
	RecordInbound(ctx context.Context, phone string, at time.Time) error
	// LinkUserID records that the business-scoped user ID userID belongs to
	// phone. Meta sends both while it still shares the number, and only the
	// BSUID once the person hides it; the link is what keeps that person one
	// conversation, one FIFO group and one notifier window instead of two.
	//
	// It does not expire: the moment it is needed is precisely when Meta has
	// stopped sending the phone, so nothing could refresh it. A later message
	// carrying both IDs overwrites it, which is how a number change lands.
	LinkUserID(ctx context.Context, userID, phone string) error
	// PhoneForUserID returns the phone last linked to userID, or "" when none
	// is known.
	PhoneForUserID(ctx context.Context, userID string) (string, error)
	// Active reports whether phone's session is still open as of `now`.
	Active(ctx context.Context, phone string, now time.Time) (bool, error)
	// ActiveUntil reports when phone's window closes, which is what a caller
	// needs to explain a non-delivery: "the window shut at 14:20" and "this
	// phone never messaged us" are different problems with different fixes, and
	// a bare Active cannot tell them apart.
	//
	// A zero time means no session record exists. Because records self-expire
	// via TTL, that covers both "never messaged us" and "messaged us long
	// enough ago that the record is gone" — indistinguishable by design.
	ActiveUntil(ctx context.Context, phone string) (time.Time, error)
	// Processed answers the domain's question — "já respondemos esta mensagem?"
	// — as of now. The worker asks it before doing any work, so a redelivery
	// costs a read instead of a second Gemini turn and a second answer.
	//
	// It is a different question from the queue's transport dedup, which only
	// covers "esta mensagem chegou duas vezes agora" and expires with a window
	// that belongs to SQS (ADR-029). An empty messageID is never processed
	// (there is nothing to remember it by).
	Processed(ctx context.Context, messageID string, now time.Time) (bool, error)
	// MarkProcessed records that messageID has been handled and reports whether
	// this call is the one that recorded it (false = someone got there first).
	//
	// It is written when the turn *ends*, not when it starts: the mark is the
	// fact that the message was answered, not a reservation that a failed turn
	// would then have to give back. The compensating Unmark it replaces never
	// worked in production anyway — the policy had no dynamodb:DeleteItem, so
	// every retry was answered "ignoring duplicate" (ADR-029).
	//
	// An empty messageID always returns true (nothing to dedup on).
	MarkProcessed(ctx context.Context, messageID string, now time.Time) (bool, error)
}
