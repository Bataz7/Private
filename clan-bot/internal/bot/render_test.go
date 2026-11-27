package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
	"clanbot/internal/store/storetest"
	"clanbot/internal/tracker"
)

const testGuild snowflake.ID = 900000000000000001

// limits enforced by Discord for Components V2 messages.
const (
	maxComponents = 40
	maxTextChars  = 4000
)

type stats struct {
	components int
	text       int
}

// validate walks a raw component tree (JSON) and reports violations of Discord's rules.
func validate(t *testing.T, name string, raw any, st *stats, parentType float64) {
	t.Helper()
	switch v := raw.(type) {
	case []any:
		for _, c := range v {
			validate(t, name, c, st, parentType)
		}
	case map[string]any:
		typ, _ := v["type"].(float64)
		st.components++
		if id, ok := v["custom_id"].(string); ok {
			if len(id) > 100 || !strings.HasPrefix(id, "/") {
				t.Errorf("%s: bad custom_id %q", name, id)
			}
		}
		switch int(typ) {
		case int(discord.ComponentTypeActionRow):
			children, _ := v["components"].([]any)
			if len(children) == 0 || len(children) > 5 {
				t.Errorf("%s: action row with %d children", name, len(children))
			}
			selects := 0
			for _, c := range children {
				if ct := c.(map[string]any)["type"].(float64); ct != float64(discord.ComponentTypeButton) {
					selects++
				}
			}
			if selects > 0 && len(children) != 1 {
				t.Errorf("%s: select menu sharing an action row", name)
			}
		case int(discord.ComponentTypeSection):
			if v["accessory"] == nil {
				t.Errorf("%s: section without accessory", name)
			}
		case int(discord.ComponentTypeTextDisplay):
			s, _ := v["content"].(string)
			if strings.TrimSpace(s) == "" {
				t.Errorf("%s: empty text display", name)
			}
			st.text += len([]rune(s))
		case int(discord.ComponentTypeButton):
			label, _ := v["label"].(string)
			if len([]rune(label)) > 80 || (label == "" && v["emoji"] == nil) {
				t.Errorf("%s: bad button label %q", name, label)
			}
		case int(discord.ComponentTypeStringSelectMenu):
			opts, _ := v["options"].([]any)
			if len(opts) == 0 || len(opts) > 25 {
				t.Errorf("%s: select with %d options", name, len(opts))
			}
			if mx, ok := v["max_values"].(float64); ok && int(mx) > len(opts) {
				t.Errorf("%s: max_values %v > options %d", name, mx, len(opts))
			}
			for _, o := range opts {
				om := o.(map[string]any)
				if l := len([]rune(om["label"].(string))); l == 0 || l > 100 {
					t.Errorf("%s: option label length %d", name, l)
				}
				if d, ok := om["description"].(string); ok && len([]rune(d)) > 100 {
					t.Errorf("%s: option description too long", name)
				}
			}
		}
		for _, key := range []string{"components", "accessory", "items"} {
			if child, ok := v[key]; ok && key != "items" {
				validate(t, name, child, st, typ)
			}
		}
	}
}

func checkComponents(t *testing.T, name string, comps []discord.LayoutComponent) {
	t.Helper()
	b, err := json.Marshal(comps)
	if err != nil {
		t.Fatalf("%s: marshal: %v", name, err)
	}
	var raw any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	st := &stats{}
	validate(t, name, raw, st, 0)
	t.Logf("%-28s components=%2d text=%4d", name, st.components, st.text)
	if st.components > maxComponents {
		t.Errorf("%s: %d components (max %d)", name, st.components, maxComponents)
	}
	if st.text > maxTextChars {
		t.Errorf("%s: %d text characters (max %d)", name, st.text, maxTextChars)
	}
}

func checkModal(t *testing.T, name string, m discord.ModalCreate) {
	t.Helper()
	if l := len([]rune(m.Title)); l == 0 || l > 45 {
		t.Errorf("%s: modal title length %d", name, l)
	}
	if len(m.CustomID) > 100 {
		t.Errorf("%s: modal custom id too long", name)
	}
	if len(m.Components) == 0 || len(m.Components) > 5 {
		t.Errorf("%s: modal with %d components", name, len(m.Components))
	}
	for _, c := range m.Components {
		if lbl, ok := c.(discord.LabelComponent); ok {
			if l := len([]rune(lbl.Label)); l == 0 || l > 45 {
				t.Errorf("%s: label %q length %d", name, lbl.Label, l)
			}
			if ti, ok := lbl.Component.(discord.TextInputComponent); ok && ti.MaxLength > 0 && len([]rune(ti.Value)) > ti.MaxLength {
				t.Errorf("%s: prefilled value longer than max length", name)
			}
		}
	}
}

func testBot(t *testing.T, be storetest.Backend) (*Bot, *store.Store) {
	t.Helper()
	s := storetest.Open(t, be, time.UTC)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := New(s, tracker.New(s, log), log)
	b.Client = &disgobot.Client{Caches: cache.New(cache.WithCaches(cache.FlagMembers, cache.FlagGuilds, cache.FlagRoles))}
	return b, s
}

func TestRenderAllViews(t *testing.T) { storetest.Each(t, testRenderAllViews) }

func testRenderAllViews(t *testing.T, be storetest.Backend) {
	ctx := context.Background()
	b, s := testBot(t, be)

	// a busy server: 30 clans, the first one full of members with activity
	var clans []store.Clan
	for i := 0; i < 30; i++ {
		c, err := s.CreateClan(ctx, store.ClanCreate{
			GuildID: testGuild, Name: fmt.Sprintf("كلان الذيب الأسطوري %02d", i), Tag: fmt.Sprintf("T%02d", i),
			LeaderID: snowflake.ID(1000 + i), MaxMembers: 60,
		})
		if err != nil {
			t.Fatal(err)
		}
		clans = append(clans, c)
	}
	desc := strings.Repeat("وصف طويل للكلان ", 30)
	icon := "https://cdn.example.com/icon.png"
	banner := "https://cdn.example.com/banner.png"
	main, err := s.UpdateClan(ctx, clans[0].ID, store.ClanUpdate{Description: &desc, IconURL: &icon, BannerURL: &banner})
	if err != nil {
		t.Fatal(err)
	}
	var deltas []store.Delta
	for u := 0; u < 50; u++ {
		uid := snowflake.ID(5000 + u)
		if _, err := s.AddMember(ctx, testGuild, main.ID, uid); err != nil {
			t.Fatal(err)
		}
		deltas = append(deltas, store.Delta{GuildID: testGuild, UserID: uid, ClanID: main.ID, Day: s.Today() - int64(u%10), Messages: u * 3, Voice: u * 7, Points: u * 10})
	}
	if err := s.ApplyDeltas(ctx, deltas); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ { // max ranks
		if _, err := s.CreateRank(ctx, store.Rank{ClanID: main.ID, Name: fmt.Sprintf("رتبة إضافية طويلة الاسم %d", i), Emoji: "⭐", Level: 30 + i, Perms: store.PermInvite | store.PermKick, MinPoints: 100 * i}); err != nil {
			t.Fatal(err)
		}
	}
	answers := []store.Answer{}
	for i := 0; i < store.MaxQuestions; i++ {
		answers = append(answers, store.Answer{Question: strings.Repeat("س", 45), Answer: strings.Repeat("جواب ", 120)})
	}
	app, err := s.CreateApplication(ctx, store.Application{GuildID: testGuild, ClanID: main.ID, UserID: 7777, Answers: answers})
	if err != nil {
		t.Fatal(err)
	}
	b.Client.Caches.AddMember(discord.Member{GuildID: testGuild, User: discord.User{ID: 7777, Username: "applicant"}})
	main, _ = s.Clan(ctx, main.ID)

	leader := actor{ID: main.LeaderID, GuildID: testGuild}
	lm, _ := s.Member(ctx, testGuild, main.LeaderID)
	leader.Member = &lm
	leader.Settings, _ = s.Settings(ctx, testGuild)
	manager := actor{ID: 1, GuildID: testGuild, Manager: true, Settings: leader.Settings}
	outsider := actor{ID: 2, GuildID: testGuild, Settings: leader.Settings}

	render := func(name string, comps []discord.LayoutComponent, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		checkComponents(t, name, comps)
	}

	c, err := b.clanCard(ctx, main, outsider)
	render("clanCard", c, err)
	for page := 0; page < 4; page++ {
		c, err = b.membersPage(ctx, main, page)
		render(fmt.Sprintf("membersPage%d", page), c, err)
	}
	c, err = b.panelHome(ctx, leader, main)
	render("panel/leader", c, err)
	c, err = b.panelHome(ctx, manager, main)
	render("panel/manager", c, err)
	c, err = b.ranksView(ctx, leader, main)
	render("ranks", c, err)
	ranks, _ := s.Ranks(ctx, main.ID)
	for _, r := range ranks {
		c, err = b.rankEditor(ctx, manager, main, r)
		render("rankEditor/"+r.Name, c, err)
	}
	c, err = b.appCard(ctx, app, main)
	render("appCard", c, err)
	app, _ = s.RejectApplication(ctx, app.ID, 1, strings.Repeat("سبب ", 80), store.StatusRejected)
	c, err = b.appCard(ctx, app, main)
	render("appCard/rejected", c, err)
	c, err = b.applyMenu(ctx, outsider)
	render("applyMenu", c, err)
	for _, kind := range []string{lbClans, lbMembers} {
		for _, p := range store.Periods {
			c, err = b.leaderboardView(ctx, testGuild, kind, p, 0)
			render("leaderboard/"+kind+"/"+string(p), c, err)
		}
	}
	c, err = b.leaderboardView(ctx, testGuild, lbMembers, store.PeriodWeek, main.ID)
	render("leaderboard/clan", c, err)
	c, err = b.autoBoard(ctx, testGuild)
	render("autoBoard", c, err)
	st := leader.Settings
	for i := 0; i < 30; i++ {
		st.IgnoredChannels = append(st.IgnoredChannels, snowflake.ID(100+i))
	}
	render("setup", setupView(st), nil)

	checkModal(t, "apply", applyModal(main))
	checkModal(t, "rank/new", rankModal("/rkm/new/1", "رتبة جديدة", store.Rank{}))
	for _, r := range ranks {
		checkModal(t, "rank/edit", rankModal("/rkm/edit/"+idStr(r.ID), "تعديل "+truncate(r.Name, 30), r))
	}
}

func TestCommandsMarshal(t *testing.T) {
	b, err := json.Marshal(Commands())
	if err != nil {
		t.Fatal(err)
	}
	var cmds []map[string]any
	if err := json.Unmarshal(b, &cmds); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, opts []any)
	walk = func(path string, opts []any) {
		seenOptional := false
		if len(opts) > 25 {
			t.Errorf("%s: %d options", path, len(opts))
		}
		for _, o := range opts {
			om := o.(map[string]any)
			name := om["name"].(string)
			if d := om["description"].(string); len([]rune(d)) > 100 || d == "" {
				t.Errorf("%s %s: description length %d", path, name, len([]rune(d)))
			}
			typ := om["type"].(float64)
			if typ == 1 || typ == 2 { // sub command (group)
				sub, _ := om["options"].([]any)
				walk(path+" "+name, sub)
				continue
			}
			req, _ := om["required"].(bool)
			if req && seenOptional {
				t.Errorf("%s: required option %q after optional one", path, name)
			}
			if !req {
				seenOptional = true
			}
		}
	}
	for _, c := range cmds {
		opts, _ := c["options"].([]any)
		walk("/"+c["name"].(string), opts)
	}
}
