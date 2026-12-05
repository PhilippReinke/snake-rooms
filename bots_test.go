package main

import (
	"math/rand"
	"testing"
)

func botTestRoom(enabled bool) *room {
	return &room{
		bots: enabled, players: make(map[string]*player),
		rng: rand.New(rand.NewSource(42)),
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
				r.broadcast()
			}
		})
	}
}
