# Snake Rooms

⚠️ Vibe coded

A multiplayer snake game with public rooms, password-protected private rooms,
and optional bots. Rooms reset when the server restarts.

Run `go run .` with Go 1.27.4 or newer and open <http://127.0.0.1:8080>.
Steer with the mouse or touch, or turn with A/D or the left/right arrows.
Hold W, the up arrow, Shift, a mouse button, or the on-screen Boost button
to accelerate and shed some length.

Collect pellets to grow without a fixed length limit. Touching the circular
border or another snake causes a crash and leaves food behind.

When creating a room, choose an arena diameter from 1,500 to 6,000 units
and 0 to 12 bots. Bots play while someone is in the room and give up slots
when the arena fills with human players.

See [SERVER.md](SERVER.md) to build and deploy to the Debian VPS.
