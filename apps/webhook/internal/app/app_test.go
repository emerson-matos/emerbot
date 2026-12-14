package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/emerson/emerbot/packages/wainbound"
	"github.com/emerson/emerbot/packages/wasession"
)

func TestHandleLambdaOK(t *testing.T) {
	t.Parallel()

	client := &fakeWhatsAppClient{}
	app, queue := newTestApp(client)
	body := testTextWebhook()

	response, err := app.HandleLambda(context.Background(), events.APIGatewayV2HTTPRequest{
		Body: body,
		Headers: map[string]string{
			"x-hub-signature-256": signString(body, app.secret),
		},
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{
				Method: http.MethodPost,
			},
		},
	})
	if err != nil {
		t.Fatalf("HandleLambda returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if client.markAsReadCalls != 1 {
		t.Fatalf("expected MarkAsRead to be called once, got %d", client.markAsReadCalls)
	}
	// The webhook does not answer anybody: it hands the message over and says
	// so. Whatever the reply turns out to be is the worker's business (ADR-028).
	if client.sendReplyCalls != 0 {
		t.Fatalf("the webhook must not reply, got %d sends", client.sendReplyCalls)
	}
	if len(queue.published) != 1 {
		t.Fatalf("published %d messages, want 1", len(queue.published))
	}
	if response.Body != `{"ok":true}` {
		t.Fatalf("expected ok response body, got %s", response.Body)
	}
}

func TestHandleWebhookHTTPProcessesBatchedMessages(t *testing.T) {
	t.Parallel()

	client := &fakeWhatsAppClient{}
	app, queue := newTestApp(client)
	body := []byte(testWebhookWithTexts("oi", "olá"))

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{"X-Hub-Signature-256": signBytes(body, app.secret)},
		Body:   body,
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if client.markAsReadCalls != 2 {
		t.Fatalf("expected MarkAsRead for both messages, got %d", client.markAsReadCalls)
	}
	if len(queue.published) != 2 {
		t.Fatalf("published %d messages, want both of them", len(queue.published))
	}
}

func TestFromWAWebhookPrefersPhoneWhenPhoneNumberIsPresent(t *testing.T) {
	t.Parallel()

	body := []byte(`{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"business-phone"},"contacts":[{"user_id":"US.13491208655302741918"}],"messages":[{"from":"16315551181","from_user_id":"US.13491208655302741918","id":"wamid.1","timestamp":"1504902988","type":"text","text":{"body":"hello"}}]}}]}]}`)
	reqs, err := FromWAWebhook(body)
	if err != nil {
		t.Fatalf("FromWAWebhook returned error: %v", err)
	}
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	if reqs[0].UserID != "16315551181" {
		t.Fatalf("user ID = %q, want the phone (history and the notifier window are keyed by it)", reqs[0].UserID)
	}
}

func TestFromWAWebhookUsesBSUIDWhenPhoneNumberIsOmitted(t *testing.T) {
	t.Parallel()

	body := []byte(`{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"business-phone"},"contacts":[{"profile":{"name":"test user name","username":"@testusername"},"user_id":"US.13491208655302741918"}],"messages":[{"id":"wamid.1","timestamp":"1504902988","from_user_id":"US.13491208655302741918","type":"text","text":{"body":"hello"}}]}}]}]}`)
	reqs, err := FromWAWebhook(body)
	if err != nil {
		t.Fatalf("FromWAWebhook returned error: %v", err)
	}
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	if reqs[0].UserID != "" || reqs[0].BSUID != "US.13491208655302741918" {
		t.Fatalf("user ID = %q, BSUID = %q; want no phone and the BSUID", reqs[0].UserID, reqs[0].BSUID)
	}
}

func TestHandleResolvesBSUIDToTheLinkedPhone(t *testing.T) {
	t.Parallel()

	queue := &fakePublisher{}
	sessions := wasession.NewInMemoryStore()
	app := New(queue, &fakeWhatsAppClient{}, "secret", "verify", sessions)
	ctx := context.Background()

	// While the person still shares the number, both IDs arrive and are linked.
	if status, err := app.Handle(ctx, Request{UserID: "5511999999999", BSUID: "BR.1", MessageID: "m1", Text: "oi"}); err != nil || status != http.StatusOK {
		t.Fatalf("first message: status %d, err %v", status, err)
	}
	// Once they hide it, the BSUID alone must still be the same conversation.
	if status, err := app.Handle(ctx, Request{BSUID: "BR.1", MessageID: "m2", Text: "e agora?"}); err != nil || status != http.StatusOK {
		t.Fatalf("second message: status %d, err %v", status, err)
	}
	if len(queue.published) != 2 {
		t.Fatalf("published %d envelopes, want 2", len(queue.published))
	}
	for i, env := range queue.published {
		if env.Message.UserID != "5511999999999" {
			t.Fatalf("message %d user = %q, want the linked phone", i, env.Message.UserID)
		}
	}
	// And the notifier, which looks the window up by phone, must find it open.
	until, err := sessions.ActiveUntil(ctx, "5511999999999")
	if err != nil || until.IsZero() {
		t.Fatalf("window for the phone = %v (err %v), want it open", until, err)
	}
}

func TestHandleUnlinkedBSUIDTravelsAsItself(t *testing.T) {
	t.Parallel()

	queue := &fakePublisher{}
	app := New(queue, &fakeWhatsAppClient{}, "secret", "verify", wasession.NewInMemoryStore())

	if status, err := app.Handle(context.Background(), Request{BSUID: "BR.2", MessageID: "m1", Text: "oi"}); err != nil || status != http.StatusOK {
		t.Fatalf("status %d, err %v", status, err)
	}
	if len(queue.published) != 1 || queue.published[0].Message.UserID != "BR.2" {
		t.Fatalf("published %+v, want one envelope under the BSUID", queue.published)
	}
}

func TestHandleRetriesWhenTheLinkLookupFails(t *testing.T) {
	t.Parallel()

	queue := &fakePublisher{}
	app := New(queue, &fakeWhatsAppClient{}, "secret", "verify", failingLinks{wasession.NewInMemoryStore()})

	status, err := app.Handle(context.Background(), Request{BSUID: "BR.3", MessageID: "m1", Text: "oi"})
	if err == nil || status != http.StatusInternalServerError {
		t.Fatalf("status %d, err %v; want a 500 so Meta redelivers", status, err)
	}
	if len(queue.published) != 0 {
		t.Fatal("a message whose sender could not be resolved must not be enqueued under a guess")
	}
}

func TestHandleRejectsAMessageWithNoSender(t *testing.T) {
	t.Parallel()

	queue := &fakePublisher{}
	app := New(queue, &fakeWhatsAppClient{}, "secret", "verify", wasession.NewInMemoryStore())

	status, err := app.Handle(context.Background(), Request{MessageID: "m1", Text: "oi"})
	if err == nil || status != http.StatusBadRequest {
		t.Fatalf("status %d, err %v; want a 400 (a retry will not invent a sender)", status, err)
	}
	if len(queue.published) != 0 {
		t.Fatal("a message with no sender must not be enqueued")
	}
}

type failingLinks struct{ *wasession.InMemoryStore }

func (failingLinks) PhoneForUserID(context.Context, string) (string, error) {
	return "", errors.New("dynamodb is down")
}

func TestHandleLambdaRejectsInvalidSignature(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(&fakeWhatsAppClient{})
	rawBody := testTextWebhook()

	response, err := app.HandleLambda(context.Background(), events.APIGatewayV2HTTPRequest{
		Body:            base64.StdEncoding.EncodeToString([]byte(rawBody)),
		IsBase64Encoded: true,
		Headers: map[string]string{
			"x-hub-signature-256": signString(rawBody, "test-secre"),
		},
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{
				Method: http.MethodPost,
			},
		},
	})
	if err != nil {
		t.Fatalf("HandleLambda returned error: %v", err)
	}
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", response.StatusCode)
	}
}

func TestHandleLambdaRejectsInvalidMethod(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(&fakeWhatsAppClient{})
	response, err := app.HandleLambda(context.Background(), events.APIGatewayV2HTTPRequest{
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{
				Method: http.MethodPut,
			},
		},
	})
	if err != nil {
		t.Fatalf("HandleLambda returned error: %v", err)
	}
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected status 405, got %d", response.StatusCode)
	}
}

func TestHandleLambdaAcceptsBase64EncodedBody(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(&fakeWhatsAppClient{})
	rawBody := testTextWebhook()

	response, err := app.HandleLambda(context.Background(), events.APIGatewayV2HTTPRequest{
		Body:            base64.StdEncoding.EncodeToString([]byte(rawBody)),
		IsBase64Encoded: true,
		Headers: map[string]string{
			"x-hub-signature-256": signString(rawBody, app.secret),
		},
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{
				Method: http.MethodPost,
			},
		},
	})
	if err != nil {
		t.Fatalf("HandleLambda returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
}

func TestHandleWebhookHTTPVerification(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(&fakeWhatsAppClient{})

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodGet,
		Query: map[string]string{
			"hub.mode":         "subscribe",
			"hub.verify_token": "test-verify-token",
			"hub.challenge":    "12345",
		},
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if response.Body != "12345" {
		t.Fatalf("expected challenge body, got %s", response.Body)
	}
}

func TestHandleWebhookHTTPRejectsInvalidJSON(t *testing.T) {
	t.Parallel()

	app, _ := newTestApp(&fakeWhatsAppClient{})
	body := []byte(`{"object":`)

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{
			"X-Hub-Signature-256": signBytes(body, app.secret),
		},
		Body: body,
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", response.StatusCode)
	}
}

func TestHandleWebhookHTTPAcceptsCanonicalHeaderCase(t *testing.T) {
	t.Parallel()

	client := &fakeWhatsAppClient{}
	app, _ := newTestApp(client)
	body := []byte(testTextWebhook())

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{
			"X-Hub-Signature-256": signBytes(body, app.secret),
		},
		Body: body,
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if client.markAsReadCalls != 1 {
		t.Fatalf("expected MarkAsRead to be called once, got %d", client.markAsReadCalls)
	}
}

func TestHandleWebhookHTTPIgnoresStatusPayload(t *testing.T) {
	t.Parallel()

	client := &fakeWhatsAppClient{}
	app, queue := newTestApp(client)
	body := []byte(testStatusWebhook())

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{
			"X-Hub-Signature-256": signBytes(body, app.secret),
		},
		Body: body,
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if response.Body != `{"ok":true}` {
		t.Fatalf("expected ok response, got %s", response.Body)
	}
	if client.markAsReadCalls != 0 {
		t.Fatalf("expected MarkAsRead not to be called, got %d", client.markAsReadCalls)
	}
	if len(queue.published) != 0 {
		t.Fatalf("published %d messages, want nothing enqueued", len(queue.published))
	}
}

func TestHandleWebhookHTTPIgnoresUnsupportedMessageType(t *testing.T) {
	t.Parallel()

	client := &fakeWhatsAppClient{}
	app, queue := newTestApp(client)
	body := []byte(testImageWebhook())

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{
			"X-Hub-Signature-256": signBytes(body, app.secret),
		},
		Body: body,
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if response.Body != `{"ok":true}` {
		t.Fatalf("expected ok response, got %s", response.Body)
	}
	if client.markAsReadCalls != 0 {
		t.Fatalf("expected MarkAsRead not to be called, got %d", client.markAsReadCalls)
	}
	if len(queue.published) != 0 {
		t.Fatalf("published %d messages, want nothing enqueued", len(queue.published))
	}
}

// The webhook's answer to Meta now depends on one thing only: did the message
// reach the queue. A failure there is transient by nature — nobody will ever
// answer a message that was never enqueued — so Meta is asked to redeliver.
func TestAFailedEnqueueIsHandedBackToMeta(t *testing.T) {
	t.Parallel()

	client := &fakeWhatsAppClient{}
	app, queue := newTestApp(client)
	queue.err = errors.New("sqs is down")
	body := []byte(testWebhookWithTexts("como estamos"))

	response, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{"X-Hub-Signature-256": signBytes(body, app.secret)},
		Body:   body,
	})
	if err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("nothing was enqueued, so Meta must retry: expected 500, got %d", response.StatusCode)
	}
}

// A webhook with nowhere to put the message is broken, not idle: saying 200
// would tell Meta the message is handled and end its retries, which is the one
// way to lose a message for good.
func TestAWebhookWithoutAQueueRefusesTheMessage(t *testing.T) {
	t.Parallel()

	app := New(nil, &fakeWhatsAppClient{}, "secret", "verify", nil)

	status, err := app.Handle(context.Background(), Request{UserID: "u1", MessageID: "m1", Text: "oi"})
	if err == nil {
		t.Fatal("expected an error when there is no queue configured")
	}
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", status)
	}
}

// What goes on the queue is the message this repo already normalized, plus the
// business number the worker has to answer from — never Meta's envelope
// (ADR-028).
func TestTheEnqueuedEnvelopeCarriesWhatTheWorkerNeeds(t *testing.T) {
	t.Parallel()

	app, queue := newTestApp(&fakeWhatsAppClient{})
	body := []byte(testTextWebhook())

	if _, err := app.HandleWebhookHTTP(context.Background(), WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{"X-Hub-Signature-256": signBytes(body, app.secret)},
		Body:   body,
	}); err != nil {
		t.Fatalf("HandleWebhookHTTP returned error: %v", err)
	}
	if len(queue.published) != 1 {
		t.Fatalf("published %d messages, want 1", len(queue.published))
	}
	env := queue.published[0]
	if env.Message.UserID != "u1" || env.Message.Text != "oi" || env.Message.MessageID != "wamid.HBgLMQ" {
		t.Fatalf("message = %+v, want the extracted fields", env.Message)
	}
	if env.PhoneNumberID != "123" {
		t.Fatalf("phone number id = %q, want the one from Meta's metadata", env.PhoneNumberID)
	}
	if want := time.Date(2025, 7, 14, 4, 0, 0, 0, time.UTC); !env.Message.Timestamp.Equal(want) {
		t.Fatalf("timestamp = %v, want %v", env.Message.Timestamp, want)
	}
}

func newTestApp(client *fakeWhatsAppClient) (*App, *fakePublisher) {
	queue := &fakePublisher{}
	return New(queue, client, "test-secret", "test-verify-token", nil), queue
}

// fakePublisher stands in for the queue: the webhook's whole output is what it
// hands over and whether the handover worked.
type fakePublisher struct {
	published []wainbound.Envelope
	err       error
}

func (f *fakePublisher) Publish(_ context.Context, env wainbound.Envelope) error {
	if f.err != nil {
		return f.err
	}
	f.published = append(f.published, env)
	return nil
}

type fakeWhatsAppClient struct {
	markAsReadCalls int
	sendReplyCalls  int
	sendTextCalls   int
	lastReply       string
	lastText        string
	// sendReplyErr makes SendReply fail, which is the case that decides
	// whether a failed turn is ours to own or WhatsApp's to retry.
	sendReplyErr error
}

func (f *fakeWhatsAppClient) MarkAsRead(context.Context, string, string) error {
	f.markAsReadCalls++
	return nil
}

func (f *fakeWhatsAppClient) SendReply(_ context.Context, _, _, messageBody, _ string) error {
	f.sendReplyCalls++
	f.lastReply = messageBody
	return f.sendReplyErr
}

func (f *fakeWhatsAppClient) SendText(_ context.Context, _, _, messageBody string) error {
	f.sendTextCalls++
	f.lastText = messageBody
	return nil
}

func testWebhookWithTexts(texts ...string) string {
	msgs := make([]string, len(texts))
	for i, txt := range texts {
		msgs[i] = fmt.Sprintf(`{"from":"u1","id":"wamid.%d","timestamp":"1752465600","type":"text","text":{"body":%q}}`, i, txt)
	}
	return fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"123"},"messages":[%s]}}]}]}`, strings.Join(msgs, ","))
}

func signString(body, secret string) string {
	return signBytes([]byte(body), secret)
}

func signBytes(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func testTextWebhook() string {
	return `{
	  "object": "whatsapp_business_account",
	  "entry": [{
	    "id": "123456789",
	    "changes": [{
	      "field": "messages",
	      "value": {
	        "messaging_product": "whatsapp",
	        "metadata": {
	          "display_phone_number": "15550783881",
	          "phone_number_id": "123"
	        },
	        "contacts": [{
	          "profile": {"name": "User One"},
	          "wa_id": "u1"
	        }],
	        "messages": [{
	          "from": "u1",
	          "id": "wamid.HBgLMQ",
	          "timestamp": "1752465600",
	          "type": "text",
	          "text": {"body": "oi"}
	        }]
	      }
	    }]
	  }]
	}`
}

func testStatusWebhook() string {
	return `{
	  "object": "whatsapp_business_account",
	  "entry": [{
	    "id": "123456789",
	    "changes": [{
	      "field": "messages",
	      "value": {
	        "messaging_product": "whatsapp",
	        "metadata": {
	          "display_phone_number": "15550783881",
	          "phone_number_id": "123"
	        },
	        "statuses": [{
	          "id": "wamid.HBgLMQ",
	          "status": "read"
	        }]
	      }
	    }]
	  }]
	}`
}

func testImageWebhook() string {
	return `{
	  "object": "whatsapp_business_account",
	  "entry": [{
	    "id": "123456789",
	    "changes": [{
	      "field": "messages",
	      "value": {
	        "messaging_product": "whatsapp",
	        "metadata": {
	          "display_phone_number": "15550783881",
	          "phone_number_id": "123"
	        },
	        "contacts": [{
	          "profile": {"name": "User One"},
	          "wa_id": "u1"
	        }],
	        "messages": [{
	          "from": "u1",
	          "id": "wamid.HBgLMQ",
	          "timestamp": "1752465600",
	          "type": "image",
	          "image": {"mime_type": "image/jpeg", "sha256": "abc", "id": "media-1"}
	        }]
	      }
	    }]
	  }]
	}`
}

// The payload Meta documents for a BSUID that changed with no phone to share.
const bsuidChangeThenMessage = `{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"business-phone"},"messages":[` +
	`{"id":"wamid.sys","timestamp":"1504902988","type":"system","system":{"body":"User changed from BR.OLD to BR.NEW","user_id":"BR.NEW","previous_user_id":"BR.OLD","type":"user_changed_user_id"}},` +
	`{"id":"wamid.2","timestamp":"1504902990","from_user_id":"BR.NEW","type":"text","text":{"body":"ainda sou eu"}}` +
	`]},"field":"messages"}]}]}`

func TestParseWAWebhookReadsBSUIDChanges(t *testing.T) {
	t.Parallel()

	batch, err := ParseWAWebhook([]byte(bsuidChangeThenMessage))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(batch.IdentityChanges) != 1 {
		t.Fatalf("got %d identity changes, want 1", len(batch.IdentityChanges))
	}
	c := batch.IdentityChanges[0]
	if c.Type != "user_changed_user_id" || c.UserID != "BR.NEW" || c.PreviousUserID != "BR.OLD" || c.Phone != "" {
		t.Fatalf("change = %+v", c)
	}
	if len(batch.Messages) != 1 || batch.Messages[0].BSUID != "BR.NEW" {
		t.Fatalf("messages = %+v, want only the text message", batch.Messages)
	}
}

func TestHandleWebhookHTTPCarriesTheLinkAcrossABSUIDChange(t *testing.T) {
	t.Parallel()

	queue := &fakePublisher{}
	sessions := wasession.NewInMemoryStore()
	app := New(queue, &fakeWhatsAppClient{}, "secret", "verify", sessions)
	ctx := context.Background()
	if err := sessions.LinkUserID(ctx, "BR.OLD", "5511999999999"); err != nil {
		t.Fatal(err)
	}

	body := []byte(bsuidChangeThenMessage)
	resp, err := app.HandleWebhookHTTP(ctx, WebhookHTTPRequest{
		Method: http.MethodPost,
		Header: map[string]string{"X-Hub-Signature-256": signBytes(body, app.secret)},
		Body:   body,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, err %v", resp.StatusCode, err)
	}
	if got, _ := sessions.PhoneForUserID(ctx, "BR.NEW"); got != "5511999999999" {
		t.Fatalf("new BSUID links to %q, want the phone the old one had", got)
	}
	// The message after the change, in the same batch, is the same person.
	if len(queue.published) != 1 || queue.published[0].Message.UserID != "5511999999999" {
		t.Fatalf("published %+v, want the message under the phone", queue.published)
	}
}

func TestHandleIdentityChangeUsesThePhoneMetaShares(t *testing.T) {
	t.Parallel()

	sessions := wasession.NewInMemoryStore()
	app := New(&fakePublisher{}, &fakeWhatsAppClient{}, "secret", "verify", sessions)
	ctx := context.Background()

	// user_changed_number: a new phone and a regenerated BSUID.
	status, err := app.HandleIdentityChange(ctx, IdentityChange{Type: "user_changed_number", Phone: "5511888888888", UserID: "BR.NEW", PreviousUserID: "BR.OLD"})
	if err != nil || status != http.StatusOK {
		t.Fatalf("status %d, err %v", status, err)
	}
	if got, _ := sessions.PhoneForUserID(ctx, "BR.NEW"); got != "5511888888888" {
		t.Fatalf("new BSUID links to %q, want the new phone", got)
	}
}

func TestHandleIdentityChangeWithNothingToCarry(t *testing.T) {
	t.Parallel()

	sessions := wasession.NewInMemoryStore()
	app := New(&fakePublisher{}, &fakeWhatsAppClient{}, "secret", "verify", sessions)
	ctx := context.Background()

	status, err := app.HandleIdentityChange(ctx, IdentityChange{Type: "user_changed_user_id", UserID: "BR.NEW", PreviousUserID: "BR.UNKNOWN"})
	if err != nil || status != http.StatusOK {
		t.Fatalf("status %d, err %v; an unknown previous BSUID is not an error", status, err)
	}
	if got, _ := sessions.PhoneForUserID(ctx, "BR.NEW"); got != "" {
		t.Fatalf("linked %q out of nothing", got)
	}
}

func TestHandleIdentityChangeRetriesWhenTheLookupFails(t *testing.T) {
	t.Parallel()

	app := New(&fakePublisher{}, &fakeWhatsAppClient{}, "secret", "verify", failingLinks{wasession.NewInMemoryStore()})

	status, err := app.HandleIdentityChange(context.Background(), IdentityChange{Type: "user_changed_user_id", UserID: "BR.NEW", PreviousUserID: "BR.OLD"})
	if err == nil || status != http.StatusInternalServerError {
		t.Fatalf("status %d, err %v; want a 500, since nothing later can repair the link", status, err)
	}
}
