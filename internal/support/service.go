package support

import (
	"context"
	"time"

	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
)

// Paraphraser may reword a finished tool answer. It is nil by default and is
// never given the user's question, so user text cannot steer it.
type Paraphraser interface {
	Paraphrase(ctx context.Context, answer string) (string, error)
}

// Request is the body of POST /api/support/ask. NodeID (a menu pick) wins over
// Question (free text).
type Request struct {
	NodeID   string `json:"node_id" binding:"omitempty,max=32"`
	Question string `json:"question" binding:"omitempty,max=500"`
	OrderID  string `json:"order_id" binding:"omitempty,max=64,printascii"`
}

type Response struct {
	Answer    string   `json:"answer"`
	Node      string   `json:"node"`
	Source    string   `json:"source"` // tree | rag | refusal
	Options   []Option `json:"options"`
	ToolsUsed []string `json:"tools_used"`
	Delay     *Delay   `json:"delay,omitempty"`
}

const refusal = "I can only help with your orders: where it is, why it is late, payment, cancelling and refunds. Please pick one of the options below."

type Service struct {
	Tools *Tools
	Para  Paraphraser
}

func NewService(t *Tools) *Service { return &Service{Tools: t} }

func (s *Service) Ask(ctx context.Context, a orders.Actor, req Request) (*Response, error) {
	if req.NodeID == "" && req.Question == "" {
		return nil, httpx.BadRequest("VALIDATION_ERROR", "send node_id or question")
	}
	// Authorize the order before any routing, so a foreign order is always a 404,
	// even with an off-topic question.
	var view *OrderView
	if req.OrderID != "" {
		v, err := s.Tools.GetOrder(ctx, req.OrderID, a)
		if err != nil {
			return nil, err
		}
		view = v
	}

	if req.NodeID != "" {
		n, ok := Lookup(req.NodeID)
		if !ok {
			return nil, httpx.BadRequest("VALIDATION_ERROR", "unknown node_id")
		}
		return s.render(ctx, n, view, "tree")
	}
	if id, ok := Route(req.Question); ok {
		n, _ := Lookup(id)
		return s.render(ctx, n, view, "tree")
	}
	if sec, ok := SearchFAQ(req.Question); ok {
		root, _ := Lookup("root")
		return &Response{Answer: sec.Body, Node: "faq:" + sec.ID, Source: "rag", Options: OptionsOf(root), ToolsUsed: []string{}}, nil
	}
	root, _ := Lookup("root")
	return &Response{Answer: refusal, Node: "root", Source: "refusal", Options: OptionsOf(root), ToolsUsed: []string{}}, nil
}

func (s *Service) render(ctx context.Context, n *Node, v *OrderView, source string) (*Response, error) {
	r := &Response{Node: n.ID, Source: source, Options: OptionsOf(n), ToolsUsed: []string{}}
	switch n.Kind {
	case Menu, Handoff:
		r.Answer = n.Text
	case FAQ:
		sec, _ := faqByID(n.FAQ)
		r.Answer = sec.Body
	case Tool:
		if v == nil {
			r.Answer = "Which order do you mean? Send its order_id with your question."
			return r, nil
		}
		a, err := s.Tools.Answer(ctx, n.ID, v)
		if err != nil {
			return nil, err
		}
		r.Answer, r.ToolsUsed, r.Delay = a.Text, a.ToolsUsed, a.Delay
		if s.Para != nil {
			pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if p, err := s.Para.Paraphrase(pctx, a.Text); err == nil && p != "" {
				r.Answer = p
			}
		}
	}
	return r, nil
}
