package bot

import (
	"testing"

	"github.com/disgoorg/disgo/discord"
)

// TestValidatorCatchesErrors makes sure the render validator is not a no-op.
func TestValidatorCatchesErrors(t *testing.T) {
	inner := &testing.T{}
	bad := []discord.LayoutComponent{discord.NewContainer(
		discord.NewSection(discord.NewTextDisplay("x")),
		discord.NewActionRow(discord.NewStringSelectMenu("/x", "p")),
	)}
	done := make(chan struct{})
	go func() { defer close(done); checkComponents(inner, "bad", bad) }()
	<-done
	if !inner.Failed() {
		t.Fatal("validator accepted a section without accessory and an empty select")
	}
}
