package bot

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"

	"clanbot/internal/store"
)

// Palette used across the bot.
const (
	colorPrimary = 0x5865F2
	colorSuccess = 0x43B581
	colorDanger  = 0xED4245
	colorWarn    = 0xFAA61A
	colorGold    = 0xF1C40F
	colorMuted   = 0x2B2D31
)

var noMentions = &discord.AllowedMentions{Parse: []discord.AllowedMentionType{}}

// msg builds a Components V2 message. Mentions never ping unless explicitly allowed.
func msg(components ...discord.LayoutComponent) discord.MessageCreate {
	return discord.MessageCreate{
		Flags:           discord.MessageFlagIsComponentsV2,
		Components:      components,
		AllowedMentions: noMentions,
	}
}

// ephemeral builds an ephemeral Components V2 message.
func ephemeral(components ...discord.LayoutComponent) discord.MessageCreate {
	m := msg(components...)
	m.Flags = m.Flags.Add(discord.MessageFlagEphemeral)
	return m
}

// upd builds a message update replacing all components.
func upd(components ...discord.LayoutComponent) discord.MessageUpdate {
	return discord.MessageUpdate{
		Components:      &components,
		AllowedMentions: noMentions,
	}
}

// box is a container with a title line and a body.
func box(color int, title, body string) discord.ContainerComponent {
	parts := []discord.ContainerSubComponent{discord.NewTextDisplay("### " + title)}
	if body != "" {
		parts = append(parts, discord.NewTextDisplay(body))
	}
	return discord.NewContainer(parts...).WithAccentColor(color)
}

func errorBox(text string) discord.ContainerComponent {
	return box(colorDanger, "❌ ما تقدر", text)
}
func successBox(text string) discord.ContainerComponent { return box(colorSuccess, "✅ تم", text) }
func warnBox(title, text string) discord.ContainerComponent {
	return box(colorWarn, "⚠️ "+title, text)
}

func text(s string) discord.TextDisplayComponent { return discord.NewTextDisplay(s) }
func textf(format string, a ...any) discord.TextDisplayComponent {
	return discord.NewTextDisplay(fmt.Sprintf(format, a...))
}
func sep() discord.SeparatorComponent       { return discord.NewSmallSeparator() }
func bigSep() discord.SeparatorComponent    { return discord.NewLargeSeparator() }
func emoji(e string) discord.ComponentEmoji { return discord.ComponentEmoji{Name: e} }

// footer renders a small grey line.
func footer(s string) discord.TextDisplayComponent { return discord.NewTextDisplay("-# " + s) }

func clanColor(c store.Clan) int {
	if c.Color != 0 {
		return c.Color
	}
	return colorPrimary
}

// header returns a section with an optional thumbnail accessory.
func header(content, thumbnail string) discord.ContainerSubComponent {
	if thumbnail == "" {
		return discord.NewTextDisplay(content)
	}
	return discord.NewSection(discord.NewTextDisplay(content)).WithAccessory(discord.NewThumbnail(thumbnail))
}

func medal(i int) string {
	switch i {
	case 0:
		return "🥇"
	case 1:
		return "🥈"
	case 2:
		return "🥉"
	}
	return "`#" + strconv.Itoa(i+1) + "`"
}

func mention(id fmt.Stringer) string { return "<@" + id.String() + ">" }

func ts(t time.Time, style string) string {
	return fmt.Sprintf("<t:%d:%s>", t.Unix(), style)
}

// num formats an integer with thousands separators.
func num(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// minutes renders a duration in minutes as "3س 20د".
func minutes(m int) string {
	if m < 60 {
		return strconv.Itoa(m) + "د"
	}
	h, r := m/60, m%60
	if r == 0 {
		return num(h) + "س"
	}
	return num(h) + "س " + strconv.Itoa(r) + "د"
}

// bar renders a progress bar.
func bar(value, max, width int) string {
	if max <= 0 {
		max = 1
	}
	filled := value * width / max
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	return strings.Repeat("▰", filled) + strings.Repeat("▱", width-filled)
}

// spark renders a sparkline of values.
func spark(values []int) string {
	ticks := []rune("▁▂▃▄▅▆▇█")
	max := 0
	for _, v := range values {
		if v > max {
			max = v
		}
	}
	var b strings.Builder
	for _, v := range values {
		if max == 0 {
			b.WriteRune(ticks[0])
			continue
		}
		b.WriteRune(ticks[v*(len(ticks)-1)/max])
	}
	return b.String()
}

// truncate shortens s to n runes.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// quote prefixes every line with "> ".
func quote(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// parseColor parses "#ff8800", "ff8800" or "0xff8800".
func parseColor(s string) (int, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "#"), "0x")
	if s == "" {
		return 0, true
	}
	v, err := strconv.ParseInt(s, 16, 32)
	if err != nil || v < 0 || v > 0xFFFFFF {
		return 0, false
	}
	return int(v), true
}

func colorHex(c int) string {
	if c == 0 {
		return ""
	}
	return fmt.Sprintf("#%06X", c)
}

func onOff(b bool) string {
	if b {
		return "✅ مفعّل"
	}
	return "❌ معطّل"
}

func validURL(s string) bool {
	return s == "" || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

func idStr(id int64) string { return strconv.FormatInt(id, 10) }

func parseID(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}

func permLines(p store.Perm) string {
	var out []string
	for _, info := range store.PermList {
		if p.Has(info.Perm) {
			out = append(out, info.Emoji+" "+info.Name)
		}
	}
	if len(out) == 0 {
		return "بدون صلاحيات"
	}
	return strings.Join(out, " • ")
}
