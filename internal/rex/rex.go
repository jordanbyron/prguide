// Package rex opens the panes a review runs in.
package rex

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// Runner runs the rex command.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

// Pane describes a terminal to open.
type Pane struct {
	Label   string
	Dir     string
	Env     map[string]string
	Command []string
}

func (p Pane) argv() []string {
	if len(p.Env) == 0 {
		return p.Command
	}
	argv := []string{"env"}
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		argv = append(argv, k+"="+p.Env[k])
	}
	return append(argv, p.Command...)
}

// Split says where a pane goes relative to another.
type Split struct {
	Anchor    string
	Direction string
	Ratio     int
	Focus     bool
}

// OpenTab opens pane in a new tab and returns its block ID.
func OpenTab(ctx context.Context, rex Runner, pane Pane) (string, error) {
	args := []string{"window", "new", pane.Label, "-c", pane.Dir, "--json", "--"}
	out, err := rex.Run(ctx, "", "rex", append(args, pane.argv()...)...)
	if err != nil {
		return "", fmt.Errorf("opening a Rex tab: %w", err)
	}
	return firstBlock(out)
}

// OpenSplit opens pane beside the split's anchor and returns its block ID.
func OpenSplit(ctx context.Context, rex Runner, pane Pane, split Split) (string, error) {
	out, err := rex.Run(ctx, "", "rex", splitArgs(pane, split)...)
	if err != nil {
		return "", fmt.Errorf("opening a Rex pane: %w", err)
	}
	return firstBlock(out)
}

// Wait returns once the program in block has exited.
func Wait(ctx context.Context, rex Runner, block string) {
	// The exit status is the program's own, and a block that closed before
	// the wait began reports 1, so neither says anything went wrong here.
	_, _ = rex.Run(ctx, "", "rex", "wait", block)
}

func splitArgs(pane Pane, split Split) []string {
	args := []string{
		"split", "--split=" + split.Direction, "--ratio", strconv.Itoa(split.Ratio),
		"--label", pane.Label, "-c", pane.Dir, "--focus=" + strconv.FormatBool(split.Focus), "--json",
	}
	if split.Anchor != "" {
		args = append(args, "-b", split.Anchor)
	}
	args = append(args, "--")
	return append(args, pane.argv()...)
}

func firstBlock(out []byte) (string, error) {
	var created struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &created); err != nil || len(created.BlockIDs) == 0 {
		return "", fmt.Errorf("rex did not say which pane it opened: %s", out)
	}
	return created.BlockIDs[0], nil
}

// Float lifts block out of its tab's layout into a floating layer that covers
// bounds, given as x, y, width and height in fractions of the tab, and
// returns the layer. Rex's commands cannot float a pane, so this goes through
// its API.
func Float(ctx context.Context, rex Runner, block string, bounds [4]float64) (string, error) {
	args, _ := json.Marshal(map[string]any{"block_id": block, "bounds": bounds})
	out, err := rex.Run(ctx, "", "rex", "api", "call", "-s", block, "session.float_block", string(args))
	if err != nil {
		return "", fmt.Errorf("floating a Rex pane: %w", err)
	}
	var floated struct {
		LayerID string `json:"layer_id"`
	}
	if err := json.Unmarshal(out, &floated); err != nil || floated.LayerID == "" {
		return "", fmt.Errorf("rex did not say which layer it made: %s", out)
	}
	return floated.LayerID, nil
}

// MoveLayer puts a floating layer at bounds. inside is any pane of the same
// session.
func MoveLayer(ctx context.Context, rex Runner, inside, layer string, bounds [4]float64) error {
	args, _ := json.Marshal(map[string]any{"layer_id": layer, "bounds": bounds})
	if _, err := rex.Run(ctx, "", "rex", "api", "call", "-s", inside, "session.resize_layer", string(args)); err != nil {
		return fmt.Errorf("moving a Rex layer: %w", err)
	}
	return nil
}

// ShowLayer brings a floating layer to the front and focuses it, or with
// show false minimizes it; its programs keep running either way. inside is
// any pane of the same session.
func ShowLayer(ctx context.Context, rex Runner, inside, layer string, show bool) error {
	state := map[string]any{"layer_id": layer, "state": "minimized"}
	if show {
		state["state"], state["focus"] = "normal", true
	}
	args, _ := json.Marshal(state)
	if _, err := rex.Run(ctx, "", "rex", "api", "call", "-s", inside, "session.set_layer_state", string(args)); err != nil {
		return fmt.Errorf("showing a Rex layer: %w", err)
	}
	return nil
}

// LayerShowing reports whether a floating layer is on screen.
func LayerShowing(ctx context.Context, rex Runner, inside, layer string) (bool, error) {
	out, err := rex.Run(ctx, "", "rex", "api", "call", "-s", inside, "session.view", "{}")
	if err != nil {
		return false, fmt.Errorf("reading the Rex layout: %w", err)
	}
	var view struct {
		Windows []struct {
			Layers []struct {
				LayerID string `json:"layer_id"`
				State   string `json:"state"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return false, fmt.Errorf("reading the Rex layout: %w", err)
	}
	for _, window := range view.Windows {
		for _, l := range window.Layers {
			if l.LayerID == layer {
				return l.State != "minimized", nil
			}
		}
	}
	return false, fmt.Errorf("the guide's pane is gone")
}

// Close closes a pane, ending whatever runs in it.
func Close(ctx context.Context, rex Runner, block string) error {
	if _, err := rex.Run(ctx, "", "rex", "block", "close", block); err != nil {
		return fmt.Errorf("closing a Rex pane: %w", err)
	}
	return nil
}

// Open opens url in the browser on the machine the person is sitting at,
// which may not be the one prguide runs on.
func Open(ctx context.Context, rex Runner, url string) error {
	if _, err := rex.Run(ctx, "", "rex", "open", url); err != nil {
		return fmt.Errorf("opening %s: %w", url, err)
	}
	return nil
}

// Focus moves focus to block, for a pane that sits in the tab's layout rather
// than a floating layer.
func Focus(ctx context.Context, rex Runner, block string) error {
	if _, err := rex.Run(ctx, "", "rex", "focus", "-s", block, block); err != nil {
		return fmt.Errorf("focusing a Rex pane: %w", err)
	}
	return nil
}

// Type enters text into the program running in block without pressing Return,
// so the person can finish the line themselves.
func Type(ctx context.Context, rex Runner, block, text string) error {
	if _, err := rex.Run(ctx, "", "rex", "send", "-b", block, "--", text); err != nil {
		return fmt.Errorf("typing into a Rex pane: %w", err)
	}
	return nil
}

// Say types text into the program running in block and presses Return, which
// is how a key pressed in the viewer reaches the agent in the next pane.
func Say(ctx context.Context, rex Runner, block, text string) error {
	if err := Type(ctx, rex, block, text); err != nil {
		return err
	}
	if _, err := rex.Run(ctx, "", "rex", "send-key", "-b", block, "enter"); err != nil {
		return fmt.Errorf("typing into a Rex pane: %w", err)
	}
	return nil
}
