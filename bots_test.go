package main

import (
	"math/rand"
	"testing"
)

func botTestRoom(enabled bool) *room {
	settings := roomSettings{arenaSize: defaultArenaSize}
	if enabled {
		settings.botCount, settings.fillBots = legacyBotCount, true
	}
	return &room{
		settings: settings, players: make(map[string]*player),
		rng: rand.New(rand.NewSource(42)),
	}
}

func TestConfiguredBotsGiveSlotsToHumans(t *testing.T) {
	r := botTestRoom(false)
	r.settings.botCount = len(botIDs)
	for range maxPlayers {
		id := newID()
		if !r.add(&client{id: id}, id) {
			t.Fatal("configured bots prevented a human from joining")
		}
		humans := int(r.count.Load())
		if want := min(humans+r.settings.botCount, maxPlayers); len(r.players) != want {
			t.Fatalf("got %d snakes with %d humans, want %d", len(r.players), humans, want)
		}
	}
	for id := range r.players {
		r.remove(id)
		break
	}
	if r.players[botIDs[0]] == nil {
		t.Fatal("a bot should rejoin when a slot opens up")
	}
}

func TestBotBreaksOutOfAnOrbit(t *testing.T) {
	r := botTestRoom(false)
	r.settings.arenaSize = minArenaSize
	r.settings.botCount = 1
	p := &player{id: botIDs[0]}
	r.spawn(p)
	r.players[p.id] = p
	head := r.center()
	p.trail.reset(head, 0)
	p.angle, p.wanted = 0, 0
	p.bot.checkpoint = head
	r.tick = p.bot.checkTick
	// This pellet sits inside the bot's turning circle.
	r.food.init(r.settings.arenaSize)
	r.food.add(food{X: int(head.X), Y: int(head.Y) + 22, Mass: 2}, false)
	r.steerBot(p)
	if p.bot.escapeUntil <= r.tick {
		t.Fatal("a bot that made no progress should give up on the nearby bait")
	}
	for range 2 * tickRate {
		r.step()
	}
	if distanceSquared(head, p.trail.head) < 160*160 || p.life != 1 {
		t.Fatal("the bot should leave the area without crashing")
	}
}

func TestBotPopulation(t *testing.T) {
	r := botTestRoom(true)
	for _, id := range []string{"a", "b", "c", "d"} {
		r.add(&client{id: id}, id)
		if len(r.players) != 4 {
			t.Fatal("expected four snakes as humans replace bots")
		}
	}
	for _, id := range botIDs {
		if r.players[id] != nil {
			t.Fatal("four humans should have the arena to themselves")
		}
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		r.remove(id)
	}
	if len(r.players) != 0 || r.count.Load() != 0 {
		t.Fatal("empty rooms must have no snakes to simulate")
	}
}

func BenchmarkRoomTick(b *testing.B) {
	for name, enabled := range map[string]bool{"solo": false, "bots": true} {
		b.Run(name, func(b *testing.B) {
			r := botTestRoom(enabled)
			r.add(&client{id: "human"}, "Human")
			for b.Loop() {
				r.step()
				if r.tick%snapshotEvery == 0 {
					r.broadcast()
				}
			}
		})
	}
}
