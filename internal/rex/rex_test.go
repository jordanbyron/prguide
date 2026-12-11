package rex_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/rex"
)

type fakeRunner struct {
	calls [][]string
	err   error
}

func (f *fakeRunner) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	return nil, f.err
}

func TestTypeDoesNotPressReturn(t *testing.T) {
	r := &fakeRunner{}
	require.NoError(t, rex.Type(context.Background(), r, "block-1", "Draft a comment on a.go:2: "))
	require.Equal(t, [][]string{
		{"rex", "send", "-b", "block-1", "--", "Draft a comment on a.go:2: "},
	}, r.calls)
}

func TestSayTypesAndPressesReturn(t *testing.T) {
	r := &fakeRunner{}
	require.NoError(t, rex.Say(context.Background(), r, "block-1", "hello"))
	require.Equal(t, [][]string{
		{"rex", "send", "-b", "block-1", "--", "hello"},
		{"rex", "send-key", "-b", "block-1", "enter"},
	}, r.calls)
}

func TestFocusTargetsTheBlockAndItsSession(t *testing.T) {
	r := &fakeRunner{}
	require.NoError(t, rex.Focus(context.Background(), r, "block-1"))
	require.Equal(t, [][]string{
		{"rex", "focus", "-s", "block-1", "block-1"},
	}, r.calls)

	r.err = errors.New("gone")
	err := rex.Focus(context.Background(), r, "block-1")
	require.ErrorContains(t, err, "focusing a Rex pane")
	require.ErrorIs(t, err, r.err)
}
