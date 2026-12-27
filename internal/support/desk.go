package support

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"tomatolive/internal/eta"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
	"tomatolive/internal/realtime"
	"tomatolive/internal/routing"
)

// Facts is everything an answer may rest on, read from the database.
type Facts struct {
	OrderID       string       `json:"order_id"`
	Status        order.Status `json:"status"`
	Paid          bool         `json:"paid"`
	RiderAssigned bool         `json:"rider_assigned"`
	Timeline      []model.Step `json:"timeline"`
	ETASeconds    *int         `json:"eta_seconds,omitempty"`
	PromisedAt    time.Time    `json:"promised_at,omitzero"`
	Late          bool         `json:"late"`
	DelayReason   DelayReason  `json:"delay_reason,omitempty"`
}

const (
	defaultModel = "claude-haiku-5-5"
	defaultURL   = "https://api.anthropic.com"
	modelTimeout = 12 * time.Second
	maxTurns     = 4
)

type Desk struct {
	Store                  model.Store
	Router                 routing.Router
	APIKey, Model, BaseURL string
}

func ended(s order.Status) bool { return s == order.Delivered || s == order.Cancelled }

// Gather reads the facts. The caller must already have checked that the
// order belongs to whoever is asking.
func (d Desk) Gather(ctx context.Context, o model.Order, now time.Time) (Facts, error) {
	f := Facts{OrderID: o.ID, Status: o.Status, Paid: o.Paid, RiderAssigned: o.RiderID != "", PromisedAt: o.PromisedAt}
	var err error
	if f.Timeline, err = d.Store.History(ctx, o.ID); err != nil {
		return f, err
	}
	if ended(o.Status) {
		return f, nil
	}
	online := false
	if o.RiderID != "" {
		rider, ok, err := d.Store.Actor(ctx, o.RiderID)
		if err != nil {
			return f, err
		}
		online = ok && rider.Online(now)
	}
	if left, ok := realtime.Estimate(ctx, d.Store, d.Router, o, now); ok {
		s := int(left.Seconds())
		f.ETASeconds = &s
		f.Late = !o.PromisedAt.IsZero() && eta.Late(now.Add(left), o.PromisedAt)
	}
	if f.Late {
		f.DelayReason = Classify(o, online, now)
	}
	return f, nil
}

var reasons = map[DelayReason]string{
	AwaitingPayment: "we are still waiting for your payment",
	RestaurantSlow:  "the restaurant has been slow to accept it",
	KitchenSlow:     "the kitchen is taking longer than expected",
	NoRider:         "we are still looking for a rider",
	RiderOffline:    "we have lost contact with your rider",
	SlowTravel:      "the journey is taking longer than planned",
}

var statuses = map[order.Status]string{
	order.Placed:    "has been placed but not yet accepted by the restaurant",
	order.Accepted:  "has been accepted and is being prepared",
	order.Ready:     "is ready at the restaurant",
	order.PickedUp:  "has been picked up and is on its way",
	order.Delivered: "has been delivered",
	order.Cancelled: "was cancelled",
}

// Template answers from the facts alone.
func Template(f Facts) string {
	text := fmt.Sprintf("Order %s %s.", f.OrderID, statuses[f.Status])
	if f.ETASeconds != nil {
		text += fmt.Sprintf(" It should arrive in about %d minutes.", (*f.ETASeconds+59)/60)
	}
	switch {
	case f.Late:
		text += " It is running late because " + reasons[f.DelayReason] + "."
	case !ended(f.Status):
		text += " It is not currently running late."
	}
	return text
}

// Answer returns the reply and "model" or "template".
func (d Desk) Answer(ctx context.Context, question string, f Facts) (string, string) {
	if d.APIKey != "" {
		ctx, cancel := context.WithTimeout(ctx, modelTimeout)
		defer cancel()
		text, err := d.ask(ctx, question, f)
		if err == nil {
			return text, "model"
		}
		log.Printf("support: %v", err)
	}
	return Template(f), "template"
}

const system = `You are Tomato's order support assistant. Answer the customer's question about their order in at most three sentences.
Call the tools to get the facts, and state only what they return. Never guess a status, time or cause. If the tools do not say, say you do not know.
You can only read information: you cannot cancel, refund or change anything.`

// The tools take no input: they are bound to the one order that was
// checked against the caller's token.
var tools = []struct{ name, description string }{
	{"get_order_status", "Current status of the order, whether it is paid and whether a rider is assigned."},
	{"get_order_timeline", "What has happened to the order and when (UTC)."},
	{"get_eta", "Estimated seconds until delivery and the promised time."},
	{"get_delay_reason", "Whether the order is late and, if so, why."},
}

func run(name string, f Facts) any {
	switch name {
	case "get_order_status":
		return map[string]any{"status": f.Status, "paid": f.Paid, "rider_assigned": f.RiderAssigned}
	case "get_order_timeline":
		return f.Timeline
	case "get_eta":
		return map[string]any{"eta_seconds": f.ETASeconds, "promised_at": f.PromisedAt}
	case "get_delay_reason":
		return map[string]any{"late": f.Late, "reason": reasons[f.DelayReason]}
	}
	return "unknown tool"
}

type message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ask runs the tool loop. An answer given without reading any fact is
// rejected.
func (d Desk) ask(ctx context.Context, question string, f Facts) (string, error) {
	name, base := d.Model, d.BaseURL
	if name == "" {
		name = defaultModel
	}
	if base == "" {
		base = defaultURL
	}
	var defs []map[string]any
	for _, t := range tools {
		defs = append(defs, map[string]any{"name": t.name, "description": t.description,
			"input_schema": map[string]any{"type": "object", "properties": map[string]any{}}})
	}
	messages := []message{{"user", question}}
	used := false
	for range maxTurns {
		// Thinking counts toward max_tokens, so leave room for it.
		body, err := json.Marshal(map[string]any{"model": name, "max_tokens": 2048,
			"system": system, "tools": defs, "messages": messages})
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("x-api-key", d.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("content-type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if err != nil {
			return "", err
		}
		if res.StatusCode != http.StatusOK {
			return "", fmt.Errorf("model: %s: %.200s", res.Status, raw)
		}
		var out struct {
			StopReason string            `json:"stop_reason"`
			Content    []json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", err
		}
		var text strings.Builder
		var results []map[string]any
		for _, c := range out.Content {
			var b struct{ Type, Text, ID, Name string }
			if err := json.Unmarshal(c, &b); err != nil {
				return "", err
			}
			switch b.Type {
			case "text":
				text.WriteString(b.Text)
			case "tool_use":
				v, err := json.Marshal(run(b.Name, f))
				if err != nil {
					return "", err
				}
				used = true
				results = append(results, map[string]any{"type": "tool_result", "tool_use_id": b.ID, "content": string(v)})
			}
		}
		switch {
		case out.StopReason == "tool_use" && len(results) > 0:
			// Return every block as received, thinking included.
			messages = append(messages, message{"assistant", out.Content}, message{"user", results})
		case out.StopReason == "end_turn" && used && text.Len() > 0:
			return text.String(), nil
		default:
			return "", fmt.Errorf("model: unusable reply (stop_reason %q)", out.StopReason)
		}
	}
	return "", errors.New("model: too many tool turns")
}
