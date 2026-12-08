# Snake Rooms

⚠️ Vibe coded

A multiplayer snake game with public rooms, password-protected private rooms,
and optional bots. Rooms reset when the server restarts.

Run `go run .` with Go 1.27.4 or newer and open <http://127.0.0.1:8080>.
Point with the mouse, drag to steer on touchscreens, or hold A/D or the
left/right arrows to turn. Hold Space, W, the up arrow, Shift, a mouse button,
or the on-screen Boost button to accelerate and spend some length.

Collect pellets to grow and increase your length score. Touching the circular
border or another snake causes a crash. The snake leaves a trail of bright
pellets worth more than ordinary food, which anyone can collect.

When creating a room, choose an arena diameter from 1,500 to 6,000 units
and 0 to 12 bots. Bots play while someone is in the room and give up slots
when the arena fills with human players.

The lounge lets you delete public and private rooms created in this browser.
Players in a deleted room return to the lounge.

See [SERVER.md](SERVER.md) to build and deploy to the Debian VPS.
