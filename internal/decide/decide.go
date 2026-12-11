// Package decide chooses whether Lunaria should answer a message that was
// not a direct ping. Implementations sit behind Decider so another backend
// can replace the model call later. This package does not talk to Jev.
package decide

import "context"

// Input is the small view the decider is allowed to see.
type Input struct {
	Kind       string
	ChannelID  string
	AuthorID   string
	AuthorName string
	Content    string
	Recent     string
}

// Decision is the structured result. Reason is a short justification, not a quote.
type Decision struct {
	Respond bool
	Reason  string
	Model   string
}

// Decider is the join / continuation router.
type Decider interface {
	Decide(ctx context.Context, in Input) (Decision, error)
}
