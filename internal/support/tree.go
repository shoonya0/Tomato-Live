// Package support answers customer questions from real order data.
//
// A static decision tree is the primary interface: every reply carries the
// options the user can pick next. Free text is only a fallback that maps to a
// tree node by keywords. Nothing here calls an LLM to decide what to say.
package support

import (
	"strings"
	"unicode"
)

// Kind says how a node produces its answer.
type Kind uint8

const (
	Menu    Kind = iota // fixed text plus options
	Tool                // answered from order data (see tools.go)
	FAQ                 // a section of faq.md
	Handoff             // fixed text, no promises
)

// Node is one step of the tree. Options hold child ids (not pointers, so the
// tree can contain cycles such as "back to root").
type Node struct {
	ID, Label string
	Kind      Kind
	Options   []string
	Text      string // Menu and Handoff
	FAQ       string // FAQ section id
}

var tree = []Node{
	{ID: "root", Label: "Main menu", Kind: Menu,
		Text:    "What do you need help with?",
		Options: []string{"where", "why_late", "payment", "cancel", "refund", "human"}},
	{ID: "where", Label: "Where is my order?", Kind: Tool,
		Options: []string{"why_late", "cancel", "human", "root"}},
	{ID: "why_late", Label: "Why is it late?", Kind: Tool,
		Options: []string{"where", "cancel", "human", "root"}},
	{ID: "payment", Label: "Did my payment go through?", Kind: Tool,
		Options: []string{"where", "refund", "human", "root"}},
	{ID: "cancel", Label: "Can I cancel my order?", Kind: Tool,
		Options: []string{"refund", "human", "root"}},
	{ID: "refund", Label: "How do refunds work?", Kind: FAQ, FAQ: "refund",
		Options: []string{"cancel", "human", "root"}},
	{ID: "human", Label: "Talk to a person", Kind: Handoff,
		Text:    "I can't hand this chat to a person from here. Please contact the restaurant or the support channel shown in the app.",
		Options: []string{"root"}},
}

var byID = func() map[string]*Node {
	m := make(map[string]*Node, len(tree))
	for i := range tree {
		m[tree[i].ID] = &tree[i]
	}
	return m
}()

// Lookup returns the node with this id.
func Lookup(id string) (*Node, bool) {
	n, ok := byID[id]
	return n, ok
}

// Option is what a client shows as a button.
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// OptionsOf lists the follow-ups of a node.
func OptionsOf(n *Node) []Option {
	out := make([]Option, 0, len(n.Options))
	for _, id := range n.Options {
		if c, ok := byID[id]; ok {
			out = append(out, Option{ID: c.ID, Label: c.Label})
		}
	}
	return out
}

// ---- free-text routing -------------------------------------------------

type rule struct {
	node string
	keys []string
}

// Checked in this order, so "cancel my order, I want a refund" cancels.
var rules = []rule{
	{"cancel", []string{"cancel", "cancelled", "canceled", "cancelling", "canceling", "cancellation"}},
	{"refund", []string{"refund", "refunds", "refunded", "reimburse"}},
	{"why_late", []string{"late", "delay", "delayed", "delays", "slow", "long", "overdue"}},
	{"payment", []string{"pay", "paid", "payment", "payments", "charged", "charge"}},
	{"where", []string{"where", "track", "tracking", "status", "eta"}},
	{"human", []string{"human", "agent", "person", "representative", "operator"}},
}

var nouns = set("order", "orders", "food", "delivery", "rider", "driver", "meal", "package")

// looseNouns are everyday words that mean the user's order only when owned ("my food"):
// "how long does food last" or "the best food in Tokyo" is not about an order.
var looseNouns = set("food", "meal", "package")

// looseKeys are intent words with everyday meanings ("how long", "slow cooker"). They
// count only when the question is about an order: owned, a strict noun, or a wait.
var looseKeys = set("long", "slow")

var possessive = set("my", "our")

var waiting = set("taking", "waiting")

var stop = set("a", "an", "the", "is", "it", "its", "my", "me", "i", "to", "of", "was", "why", "how",
	"can", "do", "does", "you", "please", "about", "for", "on", "in", "what", "are", "did", "when", "will",
	"be", "this", "that", "and", "s", "so", "get", "want", "with", "have", "has", "been", "am", "there", "talk")

var smalltalk = set("help", "hi", "hello", "hey", "menu", "start", "support")

var vocab = func() map[string]bool {
	v := map[string]bool{}
	for _, r := range rules {
		for _, k := range r.keys {
			v[k] = true
		}
	}
	for k := range nouns {
		v[k] = true
	}
	return v
}()

func set(w ...string) map[string]bool {
	m := make(map[string]bool, len(w))
	for _, x := range w {
		m[x] = true
	}
	return m
}

func words(q string) []string {
	q = strings.NewReplacer("\u2019", "'", "'s", " s").Replace(strings.ToLower(q))
	return strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Route maps free text to a tree node. ok=false means "not about orders":
// the caller then tries the FAQ and finally refuses.
//
// A strong match (an intent word plus an order-ish noun) routes. A weak match
// (one intent word) routes only if most content words belong to the tree
// vocabulary, so "write a poem about refunds" is not mistaken for a refund
// question. Loose nouns and keys (see looseNouns, looseKeys) need order context.
// Bare greetings and nouns return the root menu.
func Route(q string) (string, bool) {
	ws := words(q)
	if len(ws) == 0 {
		return "", false
	}
	var content []string
	owned, strict, waits := false, false, false
	for _, w := range ws {
		owned = owned || possessive[w]
		strict = strict || (nouns[w] && !looseNouns[w])
		waits = waits || waiting[w]
		if !stop[w] {
			content = append(content, w)
		}
	}
	hasNoun := strict
	for _, w := range ws {
		hasNoun = hasNoun || (looseNouns[w] && owned)
	}
	orderContext := owned || strict || waits
	if len(content) == 0 {
		return "", false
	}
	inVocab := 0
	for _, w := range content {
		if vocab[w] || smalltalk[w] {
			inVocab++
		}
	}
	for _, r := range rules {
		for _, w := range ws {
			if !contains(r.keys, w) {
				continue
			}
			if r.node == "where" && !hasNoun {
				continue // "where is Paris" is not about orders
			}
			if looseKeys[w] && !orderContext {
				continue // "how long does food last" is not about orders
			}
			if hasNoun || inVocab*2 >= len(content) {
				return r.node, true
			}
		}
	}
	if inVocab == len(content) { // greeting, "help", or a bare noun
		return "root", true
	}
	return "", false
}

func contains(list []string, w string) bool {
	for _, x := range list {
		if x == w {
			return true
		}
	}
	return false
}
