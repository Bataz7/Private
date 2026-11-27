package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"

	. "clanbot/internal/store"
	"clanbot/internal/store/storetest"
)

const guild snowflake.ID = 1000

func must[T any](t *testing.T) func(v T, err error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func TestClanLifecycle(t *testing.T) { storetest.Each(t, testClanLifecycle) }

func testClanLifecycle(t *testing.T, b storetest.Backend) {
	ctx := context.Background()
	s := storetest.Open(t, b, time.UTC)

	clan := must[Clan](t)(s.CreateClan(ctx, ClanCreate{GuildID: guild, Name: "Wolves", Tag: "WLF", LeaderID: 1, MaxMembers: 3}))
	if clan.LeaderID != 1 {
		t.Fatalf("leader = %v", clan.LeaderID)
	}
	if _, err := s.CreateClan(ctx, ClanCreate{GuildID: guild, Name: "wolves", Tag: "X", LeaderID: 2}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("expected ErrNameTaken, got %v", err)
	}
	if _, err := s.CreateClan(ctx, ClanCreate{GuildID: guild, Name: "Other", Tag: "OTH", LeaderID: 1}); !errors.Is(err, ErrAlreadyInClan) {
		t.Fatalf("expected ErrAlreadyInClan, got %v", err)
	}

	ranks := must[[]Rank](t)(s.Ranks(ctx, clan.ID))
	if len(ranks) != len(DefaultRanks) || !ranks[0].IsLeader {
		t.Fatalf("unexpected ranks %+v", ranks)
	}

	// application flow
	app := must[Application](t)(s.CreateApplication(ctx, Application{GuildID: guild, ClanID: clan.ID, UserID: 2, Answers: []Answer{{"q", "a"}}}))
	if _, err := s.CreateApplication(ctx, Application{GuildID: guild, ClanID: clan.ID, UserID: 2}); !errors.Is(err, ErrPendingExists) {
		t.Fatalf("expected ErrPendingExists, got %v", err)
	}
	app, m, err := s.AcceptApplication(ctx, app.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if app.Status != StatusAccepted || m.Rank.Level != 10 {
		t.Fatalf("accept: %+v %+v", app, m)
	}
	if _, _, err := s.AcceptApplication(ctx, app.ID, 1); !errors.Is(err, ErrAlreadyHandled) {
		t.Fatalf("expected ErrAlreadyHandled, got %v", err)
	}
	if id, _ := s.ClanIDOf(ctx, guild, 2); id != clan.ID {
		t.Fatalf("ClanIDOf = %d", id)
	}

	// invite flow + member limit
	inv := must[Invite](t)(s.CreateInvite(ctx, guild, clan.ID, 3, 1))
	if _, _, err := s.AcceptInvite(ctx, inv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMember(ctx, guild, clan.ID, 4); !errors.Is(err, ErrClanFull) {
		t.Fatalf("expected ErrClanFull, got %v", err)
	}

	// promote 2 one step
	m2 := must[MemberWithRank](t)(s.Member(ctx, guild, 2))
	up := must[Rank](t)(s.AdjacentRank(ctx, clan.ID, m2.Rank.Level, true))
	if up.Level != 20 {
		t.Fatalf("adjacent up = %d", up.Level)
	}
	if _, _, err := s.SetMemberRank(ctx, guild, 2, up.ID); err != nil {
		t.Fatal(err)
	}

	// delete the rank 2 holds, they fall back to the lower rank
	moved, fb, err := s.DeleteRank(ctx, up.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 || fb.Level != 10 {
		t.Fatalf("delete rank moved=%v fallback=%+v", moved, fb)
	}

	// transfer leadership
	ch, err := s.TransferLeadership(ctx, clan.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if ch.OldLeaderRank.Level != 80 {
		t.Fatalf("old leader rank = %+v", ch.OldLeaderRank)
	}
	clan = must[Clan](t)(s.Clan(ctx, clan.ID))
	if clan.LeaderID != 2 {
		t.Fatalf("leader after transfer = %v", clan.LeaderID)
	}

	// activity + leaderboards
	today := s.Today()
	if err := s.ApplyDeltas(ctx, []Delta{
		{GuildID: guild, UserID: 2, ClanID: clan.ID, Day: today, Messages: 5, Points: 5},
		{GuildID: guild, UserID: 2, ClanID: clan.ID, Day: today, Voice: 10, Points: 10},
		{GuildID: guild, UserID: 3, ClanID: clan.ID, Day: today - 10, Messages: 1, Points: 1},
		{GuildID: guild, UserID: 9, ClanID: 0, Day: today, Messages: 100, Points: 100},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAdjustment(ctx, Adjustment{GuildID: guild, ClanID: clan.ID, Amount: 50, Reason: "event"}); err != nil {
		t.Fatal(err)
	}
	board := must[[]ClanScore](t)(s.ClanLeaderboard(ctx, guild, s.SinceDay(PeriodWeek)))
	if len(board) != 1 || board[0].Stats.Points != 65 || board[0].Members != 3 {
		t.Fatalf("clan board %+v", board)
	}
	all := must[[]ClanScore](t)(s.ClanLeaderboard(ctx, guild, s.SinceDay(PeriodAll)))
	if all[0].Stats.Points != 66 {
		t.Fatalf("all-time clan points = %d", all[0].Stats.Points)
	}
	members := must[[]UserScore](t)(s.MemberLeaderboard(ctx, guild, clan.ID, s.SinceDay(PeriodWeek), 10))
	if len(members) != 3 || members[0].UserID != 2 || members[0].Stats.Points != 15 {
		t.Fatalf("member board %+v", members)
	}
	server := must[[]UserScore](t)(s.MemberLeaderboard(ctx, guild, 0, s.SinceDay(PeriodWeek), 10))
	if len(server) != 2 || server[0].UserID != 9 {
		t.Fatalf("server board %+v", server)
	}
	if pos := must[int](t)(s.UserRankInGuild(ctx, guild, 2, s.SinceDay(PeriodWeek))); pos != 2 {
		t.Fatalf("rank in guild = %d", pos)
	}
	stats := must[map[snowflake.ID]MemberStat](t)(s.ClanMemberStats(ctx, clan.ID, s.SinceDay(PeriodWeek)))
	if stats[2].Points != 15 || stats[3].Points != 0 || stats[3].LastDay != today-10 {
		t.Fatalf("member stats %+v", stats)
	}
	rs := must[map[int64]RankStat](t)(s.RankStats(ctx, clan.ID, s.SinceDay(PeriodWeek)))
	total := 0
	for _, v := range rs {
		total += v.Members
	}
	if total != 3 {
		t.Fatalf("rank stats %+v", rs)
	}
	if pts := must[int](t)(s.UserClanPoints(ctx, guild, 2, clan.ID)); pts != 15 {
		t.Fatalf("clan points = %d", pts)
	}
	daily := must[[]int](t)(s.DailyPoints(ctx, guild, clan.ID, 7))
	if daily[6] != 15 {
		t.Fatalf("daily %+v", daily)
	}

	// delete clan: personal history kept, clan board empty
	if _, err := s.DeleteClan(ctx, clan.ID); err != nil {
		t.Fatal(err)
	}
	if id, _ := s.ClanIDOf(ctx, guild, 2); id != 0 {
		t.Fatalf("ClanIDOf after delete = %d", id)
	}
	st := must[Stats](t)(s.UserStats(ctx, guild, 2, 0))
	if st.Points != 15 {
		t.Fatalf("user stats after delete %+v", st)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	storetest.Each(t, func(t *testing.T, b storetest.Backend) {
		ctx := context.Background()
		url := b.NewURL(t)
		s, err := Open(url, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		st := must[Settings](t)(s.Settings(ctx, guild))
		if st.MsgCooldown != 15 {
			t.Fatalf("defaults %+v", st)
		}
		for i := 0; i < 2; i++ { // insert, then update the same row
			if _, err := s.UpdateSettings(ctx, guild, func(st *Settings) {
				st.IgnoredChannels = []snowflake.ID{5, 6}
				st.DirectAdd = true
				st.MsgPoints = 3 + i
			}); err != nil {
				t.Fatal(err)
			}
		}
		fresh, err := Open(url, time.UTC) // no cache
		if err != nil {
			t.Fatal(err)
		}
		defer fresh.Close()
		st = must[Settings](t)(fresh.Settings(ctx, guild))
		if !st.DirectAdd || !st.IsIgnored(6) || st.IsIgnored(7) || st.MsgPoints != 4 {
			t.Fatalf("round trip %+v", st)
		}
	})
}

func TestDayBuckets(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Riyadh")
	s := storetest.Open(t, storetest.Backends()[0], loc)
	// 22:30 UTC is 01:30 next day in Riyadh
	a := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC)
	b := time.Date(2026, 1, 1, 22, 30, 0, 0, time.UTC)
	if s.Day(b)-s.Day(a) != 1 {
		t.Fatalf("expected day boundary in store timezone")
	}
	if got := s.DayTime(s.Day(b)); got.Day() != 2 {
		t.Fatalf("DayTime = %v", got)
	}
}

func TestConcurrentJoinsRespectLimit(t *testing.T) {
	storetest.Each(t, func(t *testing.T, b storetest.Backend) {
		ctx := context.Background()
		s := storetest.Open(t, b, time.UTC)
		clan := must[Clan](t)(s.CreateClan(ctx, ClanCreate{GuildID: guild, Name: "Race", Tag: "RC", LeaderID: 1, MaxMembers: 5}))
		const joiners = 20
		errs := make(chan error, joiners)
		for i := 0; i < joiners; i++ {
			go func(u int) {
				_, err := s.AddMember(ctx, guild, clan.ID, snowflake.ID(100+u))
				errs <- err
			}(i)
		}
		ok, full := 0, 0
		for i := 0; i < joiners; i++ {
			err := <-errs
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrClanFull):
				full++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}
		count := must[int](t)(s.MemberCount(ctx, clan.ID))
		if ok != 4 || count != 5 {
			t.Fatalf("joined=%d full=%d count=%d (want 4 joins, 5 members)", ok, full, count)
		}
	})
}

func TestUnicodeNamesAndSearch(t *testing.T) {
	storetest.Each(t, func(t *testing.T, b storetest.Backend) {
		ctx := context.Background()
		s := storetest.Open(t, b, time.UTC)
		names := []struct{ name, tag string }{{"الذيب 🐺", "ذيب"}, {"الأسد 🦁", "أسد"}, {"100%_Pro!", "PRO"}}
		for i, n := range names {
			if _, err := s.CreateClan(ctx, ClanCreate{GuildID: guild, Name: n.name, Tag: n.tag, LeaderID: snowflake.ID(10 + i)}); err != nil {
				t.Fatalf("create %q: %v", n.name, err)
			}
		}
		c := must[Clan](t)(s.ClanByName(ctx, guild, "الذيب 🐺"))
		if c.Tag != "ذيب" {
			t.Fatalf("lookup by arabic+emoji name got %+v", c)
		}
		if _, err := s.CreateClan(ctx, ClanCreate{GuildID: guild, Name: "100%_pro!", Tag: "X1", LeaderID: 50}); !errors.Is(err, ErrNameTaken) {
			t.Fatalf("names must be case-insensitive, got %v", err)
		}
		if got := must[[]Clan](t)(s.SearchClans(ctx, guild, "%", false, 25)); len(got) != 1 || got[0].Tag != "PRO" {
			t.Fatalf("search '%%' must be literal, got %d results", len(got))
		}
		if got := must[[]Clan](t)(s.SearchClans(ctx, guild, "_", false, 25)); len(got) != 1 {
			t.Fatalf("search '_' must be literal, got %d results", len(got))
		}
		if got := must[[]Clan](t)(s.SearchClans(ctx, guild, "ال", false, 25)); len(got) != 2 {
			t.Fatalf("arabic search got %d results", len(got))
		}
		desc := strings.Repeat("و", 5000) // longer than the column: must be clipped, not rejected
		if _, err := s.UpdateClan(ctx, c.ID, ClanUpdate{Description: &desc}); err != nil {
			t.Fatalf("long description: %v", err)
		}
		r := must[Rank](t)(s.LowestRank(ctx, c.ID))
		if got := must[Rank](t)(s.RankByName(ctx, c.ID, r.Name)); got.ID != r.ID {
			t.Fatalf("rank by name failed")
		}
	})
}
