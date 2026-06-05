package core

import "context"

type Actor interface {
	ID() string
	Start(ctx context.Context) error
	Tell(ctx context.Context, event Event) error
}
