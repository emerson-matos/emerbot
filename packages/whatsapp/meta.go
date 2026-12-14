package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
)

const whatsappBaseURL = "https://graph.facebook.com/v27.0"

type metaReplyPayload struct {
	MessagingProduct string       `json:"messaging_product"`
	To               string       `json:"to,omitempty"`
	Recipient        string       `json:"recipient,omitempty"`
	Text             metaTextBody `json:"text"`
	Context          metaContext  `json:"context"`
}

// metaTextPayload is a message with no reply context — Meta rejects a
// context object carrying an empty message_id, so proactive sends use this
// leaner shape instead of metaReplyPayload.
type metaTextPayload struct {
	MessagingProduct string       `json:"messaging_product"`
	To               string       `json:"to,omitempty"`
	Recipient        string       `json:"recipient,omitempty"`
	Text             metaTextBody `json:"text"`
}

type metaTextBody struct {
	Body string `json:"body"`
}

type metaContext struct {
	MessageID string `json:"message_id"`
}

type MetaClient struct {
	token  string
	client *http.Client
}

type metaReadPayload struct {
	MessagingProduct string `json:"messaging_product"`
	Status           string `json:"status"`
	MessageID        string `json:"message_id"`
}

// NewMetaClientWithClient builds a MetaClient over a caller-supplied
// *http.Client, which is how tests substitute a transport. A nil client falls
// back to http.DefaultClient.
func NewMetaClientWithClient(token string, client *http.Client) *MetaClient {
	if client == nil {
		client = http.DefaultClient
	}
	return &MetaClient{token: token, client: client}
}

func (c *MetaClient) MarkAsRead(ctx context.Context, phoneNumberID, messageID string) error {
	payload := metaReadPayload{
		MessagingProduct: "whatsapp",
		Status:           "read",
		MessageID:        messageID,
	}

	_, err := c.postJSON(ctx, phoneNumberID, payload, http.StatusOK)
	if err != nil {
		return fmt.Errorf("meta mark as read: %w", err)
	}
	return nil
}

func (c *MetaClient) SendReply(ctx context.Context, phoneNumberID, to, messageBody, replyToMessageID string) error {
	phone, recipient := metaRecipient(to)
	payload := metaReplyPayload{
		MessagingProduct: "whatsapp",
		To:               phone,
		Recipient:        recipient,
		Text:             metaTextBody{Body: messageBody},
		Context:          metaContext{MessageID: replyToMessageID},
	}

	_, err := c.postJSON(ctx, phoneNumberID, payload, http.StatusOK, http.StatusCreated)
	if err != nil {
		return fmt.Errorf("meta send reply: %w", err)
	}
	return nil
}

func (c *MetaClient) SendText(ctx context.Context, phoneNumberID, to, messageBody string) error {
	phone, recipient := metaRecipient(to)
	payload := metaTextPayload{
		MessagingProduct: "whatsapp",
		To:               phone,
		Recipient:        recipient,
		Text:             metaTextBody{Body: messageBody},
	}

	_, err := c.postJSON(ctx, phoneNumberID, payload, http.StatusOK, http.StatusCreated)
	if err != nil {
		return fmt.Errorf("meta send text: %w", err)
	}
	return nil
}

// metaRecipient chooses the Cloud API field for a phone number or a
// business-scoped user ID. BSUIDs begin with a two-letter country code and a
// period (parent BSUIDs add "ENT" after that prefix). Meta documents the code
// in upper case; either case is accepted, since a phone is digits only and
// cannot match either way, while a BSUID sent as `to` would be refused.
func metaRecipient(id string) (phone, recipient string) {
	if len(id) > 3 && isASCIILetter(id[0]) && isASCIILetter(id[1]) && id[2] == '.' {
		return "", id
	}
	return id, ""
}

func isASCIILetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func (c *MetaClient) postJSON(ctx context.Context, phoneNumberID string, payload any, expectedStatus ...int) ([]byte, error) {
	url := fmt.Sprintf("%s/%s/messages", whatsappBaseURL, phoneNumberID)
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("meta marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("meta new request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("meta post: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, fmt.Errorf("meta read response: %w", readErr)
	}

	if slices.Contains(expectedStatus, resp.StatusCode) {
		return respBody, nil
	}

	return nil, fmt.Errorf("status=%d body=%s", resp.StatusCode, string(respBody))
}
