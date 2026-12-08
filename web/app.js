"use strict";

const $ = (id) => document.getElementById(id);
const canvas = $("game");
const ctx = canvas.getContext("2d");
const colors = [
  "#75e7bd", "#f6c96b", "#fb8296", "#8ab8ff",
  "#c69bfa", "#f496d3", "#8de1e6", "#b3e476",
  "#ee533b", "#3978df", "#e7ee6a", "#b456ca",
  "#ef913e", "#389c83", "#ed4080", "#fcf4da",
  "#a86d42", "#4cc6ff", "#abb1c6", "#688b37",
  "#7554ed", "#ffd1b2", "#2dd9a0", "#b94f63",
];
let arenaSize;
let tickMs;
let renderDelay;
let pathScale;
let anchorSpacing;
let foodCellSize;
let foodColumns;
let foodCells = [];
const mapView = $("map-view");
const mapCtx = mapView.getContext("2d");
let nextMapUpdate = 0;

function pelletSprite(color, bright) {
  const sprite = document.createElement("canvas");
  sprite.width = sprite.height = 128;
  const paint = sprite.getContext("2d");
  const radius = bright ? 22 : 18;
  const glow = paint.createRadialGradient(64, 64, radius, 64, 64, 64);
  glow.addColorStop(0, color + (bright ? "86" : "55"));
  glow.addColorStop(.4, color + (bright ? "32" : "18"));
  glow.addColorStop(1, color + "00");
  paint.fillStyle = glow;
  paint.fillRect(0, 0, 128, 128);
  const core = paint.createRadialGradient(58, 56, 1, 64, 64, radius);
  core.addColorStop(0, "#fff");
  core.addColorStop(bright ? .64 : .35, "#fff");
  core.addColorStop(1, color);
  paint.beginPath();
  paint.arc(64, 64, radius, 0, Math.PI * 2);
  paint.fillStyle = core;
  paint.fill();
  return sprite;
}
const pellets = colors.slice(0, 8).map((color) => pelletSprite(color, false));
const crashPellets = colors.map((color) => pelletSprite(color, true));

const gridTile = document.createElement("canvas");
gridTile.width = gridTile.height = 48;
const gridCtx = gridTile.getContext("2d");
gridCtx.fillStyle = "#666eae48";
gridCtx.fillRect(23, 23, 2, 2);
const arenaGrid = ctx.createPattern(gridTile, "repeat");

let socket = null;
let myID = "";
let state = { players: [] };
let frames = [];
const camera = { x: 0, y: 0 };
let pointerAngle = null;
let steerTouch = null;
let lastInput = { at: -Infinity };
const pressed = new Set();
const turnKeys = new Set(["ArrowLeft", "KeyA", "ArrowRight", "KeyD"]);
let pointerBoost = false;
let boostPointer = null;
const boostKeys = ["ArrowUp", "KeyW", "ShiftLeft", "ShiftRight", "Space"];
let currentRoom = "";
let inputTimer = null;
let lastBoard = 0;
let crashUntil = 0;
let roomListRequest = 0;
let roomToDelete = null;
const deleteDialog = $("delete-dialog");

$("player-name").value = localStorage.getItem("snake-name") || "";
$("room-code").value = new URLSearchParams(location.search)
  .get("room") || "";

function showMessage(message) {
  $("message").textContent = message;
}

function playerName() {
  const name = $("player-name").value.trim();
  if (!name || [...name].length > 20) {
    showMessage("Enter a name of up to 20 characters.");
    $("player-name").focus();
    return "";
  }
  localStorage.setItem("snake-name", name);
  return name;
}

async function loadRooms() {
  const request = ++roomListRequest;
  try {
    const response = await fetch("/api/rooms");
    if (!response.ok) throw new Error("Could not load rooms");
    const rooms = await response.json();
    if (request !== roomListRequest) return;
    const list = $("room-list");
    const privateList = $("private-room-list");
    list.replaceChildren();
    privateList.replaceChildren();
    for (const room of rooms) {
      const row = document.createElement("div");
      row.className = "room-row";
      const details = document.createElement("div");
      const title = document.createElement("strong");
      const count = document.createElement("small");
      title.textContent = room.name;
      count.textContent = ` ${room.players}/24 players · Ø ${room.arenaSize}`;
      if (room.botCount) {
        count.append(` · ${room.botCount} bot${room.botCount === 1 ? "" : "s"}`);
      }
      details.append(title, count);
      const actions = document.createElement("div");
      actions.className = "room-actions";
      const button = document.createElement("button");
      button.textContent = room.players >= 24 ? "Full" : room.private ? "Join" : "Play";
      button.disabled = room.players >= 24;
      button.addEventListener("click", () => {
        if (room.private) {
          $("room-code").value = room.id;
          $("join-password").focus();
        } else {
          joinRoom(room.id, "", room.name, false);
        }
      });
      actions.append(button);
      if (room.canDelete) {
        const remove = document.createElement("button");
        remove.className = "delete-button";
        remove.textContent = "Delete";
        remove.setAttribute("aria-label", `Delete ${room.name}`);
        remove.addEventListener("click", () => {
          roomToDelete = room;
          $("delete-name").textContent = room.name;
          deleteDialog.returnValue = "";
          deleteDialog.showModal();
        });
        actions.append(remove);
      }
      row.append(details, actions);
      (room.private ? privateList : list).append(row);
    }
    const empty = list.childElementCount === 0;
    list.classList.toggle("empty", empty);
    if (empty) list.textContent = "No public rooms yet.";
    $("private-rooms").classList.toggle("hidden", privateList.childElementCount === 0);
  } catch (error) {
    if (request === roomListRequest) showMessage(error.message);
  }
}

deleteDialog.addEventListener("close", async () => {
  const room = roomToDelete;
  roomToDelete = null;
  if (!room || deleteDialog.returnValue !== "delete") return;
  try {
    const response = await fetch(`/api/rooms/${room.id}`, { method: "DELETE" });
    if (!response.ok) throw new Error((await response.json()).error);
    showMessage(`Deleted “${room.name}”.`);
  } catch (error) {
    showMessage(error.message || "Could not delete the room.");
  }
  await loadRooms();
});

function joinRoom(id, password, title, isPrivate) {
  const name = playerName();
  if (!name) return;
  if (socket) socket.close();
  clearInterval(inputTimer);
  inputTimer = null;
  showMessage("Connecting…");
  currentRoom = id;
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  const ws = new WebSocket(`${scheme}//${location.host}/ws`);
  socket = ws;
  let joined = false;

  ws.addEventListener("open", () => {
    ws.send(JSON.stringify({ type: "join", room: id, name, password }));
  });
  ws.addEventListener("message", (event) => {
    if (socket !== ws) return;
    let message;
    try { message = JSON.parse(event.data); } catch { return; }
    if (message.type === "error") {
      showMessage(message.message);
      ws.close();
    } else if (message.type === "welcome") {
      joined = true;
      myID = message.id;
      arenaSize = message.arenaSize;
      tickMs = 1000 / message.tickRate;
      renderDelay = tickMs * (message.snapshotTicks + .5);
      pathScale = message.pathScale;
      anchorSpacing = message.bodySpacing * pathScale;
      foodCellSize = message.foodCellSize;
      foodColumns = Math.ceil(arenaSize / foodCellSize);
      foodCells = [];
      camera.x = camera.y = arenaSize / 2;
      state = { players: [] };
      frames = [];
      nextMapUpdate = 0;
      lastBoard = -Infinity;
      crashUntil = 0;
      mapCtx.clearRect(0, 0, mapView.width, mapView.height);
      pressed.clear();
      pointerBoost = false;
      boostPointer = null;
      steerTouch = null;
      pointerAngle = null;
      lastInput = { at: -Infinity };
      $("room-title").textContent = title;
      $("menu").classList.add("hidden");
      $("hud").classList.remove("hidden");
      $("share").classList.toggle("hidden", !isPrivate);
      $("share-code").textContent = id;
      history.replaceState(null, "", `?room=${id}`);
      showMessage("");
      inputTimer = setInterval(sendInput, 33);
    } else if (message.type === "food") {
      foodCells[message.cell] = message.food;
    } else if (message.type === "state") {
      const previousLife = state.players.find((player) => player.id === myID)?.life;
      state = message;
      const now = performance.now();
      const me = state.players.find((player) => player.id === myID);
      if (me && previousLife !== undefined && me.life !== previousLife) {
        pointerAngle = null;
        crashUntil = now + 1500;
        lastBoard = -Infinity;
      }
      updateBoost(me);
      if (now >= nextMapUpdate) {
        drawMinimap();
        nextMapUpdate = now + 100;
      }
      // Space frames by simulation time, even when packets arrive together.
      const last = frames[frames.length - 1];
      let at = now;
      if (last) {
        const expected = last.at + (message.tick - last.tick) * tickMs;
        const drift = now - expected;
        if (Math.abs(drift) < 200) {
          at = expected + drift * .03;
        } else {
          frames = [];
        }
      }
      const players = new Map();
      for (const player of message.players) {
        const [anchor, gap, length] = player.path;
        player.headAt = anchor * anchorSpacing + gap;
        player.tailAt = player.headAt - length;
        let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
        for (const [x, y] of player.body) {
          minX = Math.min(minX, x);
          minY = Math.min(minY, y);
          maxX = Math.max(maxX, x);
          maxY = Math.max(maxY, y);
        }
        player.bounds = [minX, minY, maxX, maxY];
        players.set(player.id, player);
      }
      frames.push({ tick: message.tick, at, players });
      if (frames.length > 8) frames.shift();
      if (performance.now() - lastBoard > 500) updateBoard();
    }
  });
  ws.addEventListener("close", (event) => {
    if (socket !== ws) return;
    socket = null;
    myID = "";
    clearInterval(inputTimer);
    inputTimer = null;
    if (joined) {
      const notice = event.reason || (currentRoom ? "Disconnected from the room." : "");
      currentRoom = "";
      history.replaceState(null, "", location.pathname);
      if (event.reason === "Room was deleted." && $("room-code").value === id) {
        $("room-code").value = "";
      }
      $("hud").classList.add("hidden");
      $("share").classList.add("hidden");
      $("menu").classList.remove("hidden");
      showMessage(notice);
      loadRooms();
    } else if (!$("message").textContent ||
      $("message").textContent === "Connecting…") {
      showMessage("Could not join the room.");
    }
  });
  ws.addEventListener("error", () => {
    showMessage("Connection failed. Check the server and try again.");
  });
}

function sendInput() {
  if (!socket || socket.readyState !== WebSocket.OPEN || !myID ||
      socket.bufferedAmount > 1024) return;
  const turn = Number(pressed.has("ArrowRight") || pressed.has("KeyD")) -
    Number(pressed.has("ArrowLeft") || pressed.has("KeyA"));
  const angle = turn ? null : pointerAngle;
  const boost = pointerBoost || boostPointer !== null ||
    boostKeys.some((code) => pressed.has(code));
  const at = performance.now();
  const moved = angle !== null && (lastInput.angle == null ||
    Math.abs(Math.atan2(Math.sin(angle - lastInput.angle),
      Math.cos(angle - lastInput.angle))) >= .01);
  if (!moved && turn === lastInput.turn && boost === lastInput.boost &&
      at - lastInput.at < 1000) return;
  socket.send(JSON.stringify({ type: "input", angle, turn, boost }));
  lastInput = { angle, turn, boost, at };
}

function drawMinimap() {
  const size = mapView.width;
  // Leave enough space to show a whole marker at the arena boundary.
  const pad = 12;
  const scale = (size - 2 * pad) / (arenaSize * pathScale);
  mapCtx.clearRect(0, 0, size, size);
  mapCtx.beginPath();
  mapCtx.arc(size / 2, size / 2, size / 2 - pad, 0, Math.PI * 2);
  mapCtx.fillStyle = "#212139";
  mapCtx.fill();
  mapCtx.strokeStyle = "#bf8af9";
  mapCtx.lineWidth = 3;
  mapCtx.stroke();
  let me;
  for (const player of state.players) {
    if (player.id === myID) {
      me = player;
      continue;
    }
    const [x, y] = player.body[0];
    mapCtx.fillStyle = colors[player.color];
    mapCtx.beginPath();
    mapCtx.arc(pad + x * scale, pad + y * scale, 6, 0, Math.PI * 2);
    mapCtx.fill();
  }
  if (!me) return;
  const [x, y] = me.body[0];
  mapCtx.save();
  mapCtx.translate(pad + x * scale, pad + y * scale);
  mapCtx.rotate(me.angle);
  mapCtx.beginPath();
  mapCtx.moveTo(11, 0);
  mapCtx.lineTo(-8, -7);
  mapCtx.lineTo(-8, 7);
  mapCtx.closePath();
  mapCtx.fillStyle = "white";
  mapCtx.fill();
  mapCtx.strokeStyle = "#141426";
  mapCtx.lineWidth = 2;
  mapCtx.stroke();
  mapCtx.restore();
}

function updateBoost(me) {
  if (!me) return;
  const button = $("boost");
  const status = me.boosting ? "Boosting" :
    me.score >= state.boostFloor ? "Boost ready" : "Eat to recharge";
  if ($("boost-status").textContent === status) return;
  $("boost-status").textContent = status;
  button.setAttribute("aria-pressed", String(me.boosting));
}

function updateBoard() {
  lastBoard = performance.now();
  const players = [...state.players].sort(
    (a, b) => b.score - a.score || a.id.localeCompare(b.id),
  );
  const board = $("leaderboard");
  board.replaceChildren();
  for (const player of players.slice(0, 7)) {
    const row = document.createElement("div");
    row.className = "leader-row";
    const name = document.createElement("span");
    const score = document.createElement("span");
    name.textContent = player.name;
    name.style.color = colors[player.color];
    score.textContent = player.score;
    row.append(name, score);
    board.append(row);
  }
  const me = state.players.find((player) => player.id === myID);
  const length = me ? `Length ${me.score}` : "";
  $("score").textContent = lastBoard < crashUntil ? `Crashed · ${length}` : length;
}

function resize() {
  const pixelBudget = Math.sqrt(5_000_000 / (innerWidth * innerHeight));
  const dpr = Math.min(devicePixelRatio || 1, 2, pixelBudget);
  canvas.width = Math.round(innerWidth * dpr);
  canvas.height = Math.round(innerHeight * dpr);
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
}

function renderFrames(target) {
  if (!frames.length) return null;
  const index = frames.findIndex((frame) => frame.at >= target);
  if (index <= 0) {
    const frame = frames[index === 0 ? 0 : frames.length - 1];
    return { from: frame, to: frame, mix: 1 };
  }
  const from = frames[index - 1];
  const to = frames[index];
  return { from, to, mix: (target - from.at) / (to.at - from.at) };
}

function anchorPoint(player, index) {
  const offset = player.path[0] - index + 1;
  if (offset > 0 && offset < player.body.length - 1) return player.body[offset];
}

function tipPosition(from, to, end, position) {
  const tip = (player) => player.body[end === "headAt" ? 0 : player.body.length - 1];
  if (position === to[end]) return tip(to);
  if (position === from[end]) return tip(from);
  const earlier = from[end] < to[end] ? from : to;
  const later = earlier === from ? to : from;
  const anchor = Math.floor(position / anchorSpacing);
  const anchorAt = anchor * anchorSpacing;
  const nextAt = anchorAt + anchorSpacing;
  const previous = anchorAt > earlier[end] &&
    (anchorPoint(to, anchor) ?? anchorPoint(from, anchor));
  const next = nextAt < later[end] &&
    (anchorPoint(to, anchor + 1) ?? anchorPoint(from, anchor + 1));
  const a = previous || tip(earlier);
  const b = next || tip(later);
  const start = previous ? anchorAt : earlier[end];
  const finish = next ? nextAt : later[end];
  const mix = (position - start) / (finish - start);
  return [a[0] + (b[0] - a[0]) * mix, a[1] + (b[1] - a[1]) * mix];
}

function drawArena(left, top, width, height) {
  const radius = arenaSize / 2;
  const farX = Math.abs(camera.x - radius) + width / 2;
  const farY = Math.abs(camera.y - radius) + height / 2;
  const nearBorder = farX ** 2 + farY ** 2 >= (radius - 2) ** 2;
  if (nearBorder) {
    ctx.clearRect(left, top, width, height);
    ctx.save();
    ctx.beginPath();
    ctx.arc(radius, radius, radius, 0, Math.PI * 2);
    ctx.clip();
  }
  ctx.fillStyle = "#111327";
  ctx.fillRect(left, top, width, height);
  ctx.fillStyle = arenaGrid;
  ctx.fillRect(left, top, width, height);
  if (nearBorder) {
    ctx.restore();
    ctx.strokeStyle = "#bf8af9";
    ctx.lineWidth = 3;
    ctx.stroke();
  }
}

function drawFood(left, top, right, bottom) {
  const firstCol = Math.max(0, Math.floor(left / foodCellSize));
  const lastCol = Math.min(foodColumns - 1, Math.floor(right / foodCellSize));
  const firstRow = Math.max(0, Math.floor(top / foodCellSize));
  const lastRow = Math.min(foodColumns - 1, Math.floor(bottom / foodCellSize));
  for (let row = firstRow; row <= lastRow; row++) {
    for (let col = firstCol; col <= lastCol; col++) {
      const cell = foodCells[row * foodColumns + col];
      if (!cell) continue;
      for (const food of cell) {
        if (food.x < left || food.x > right || food.y < top || food.y > bottom) continue;
        const color = (food.x * 17 + food.y * 31) % pellets.length;
        const sprite = food.glow ? crashPellets[food.glow - 1] : pellets[color];
        const size = food.glow ? Math.min(60, 28 + 6 * Math.log2(food.mass)) :
          18 + food.mass * 3;
        ctx.drawImage(sprite, food.x - size / 2, food.y - size / 2, size, size);
      }
    }
  }
}

function snakeAt(from, to, mix) {
  if (!from) from = to;
  if (from.life !== to.life) from = to = mix < 1 ? from : to;
  const headAt = from.headAt + (to.headAt - from.headAt) * mix;
  const tailAt = from.tailAt + (to.tailAt - from.tailAt) * mix;
  return { from, to, mix, headAt, tailAt, head: tipPosition(from, to, "headAt", headAt) };
}

function drawSnake(pose) {
  const { from, to: player, headAt, tailAt, head, mix } = pose;
  const headX = head[0] / pathScale;
  const headY = head[1] / pathScale;
  const tail = tipPosition(from, player, "tailAt", tailAt);
  ctx.beginPath();
  ctx.moveTo(tail[0] / pathScale, tail[1] / pathScale);
  const oldest = Math.ceil(tailAt / anchorSpacing);
  const newest = Math.floor(headAt / anchorSpacing);
  for (let i = oldest; i <= newest; i++) {
    const p = anchorPoint(player, i) ?? anchorPoint(from, i);
    if (p) ctx.lineTo(p[0] / pathScale, p[1] / pathScale);
  }
  ctx.lineTo(headX, headY);
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  const color = colors[player.color];
  if (player.boosting) {
    ctx.strokeStyle = color + "24";
    ctx.lineWidth = 44;
    ctx.stroke();
    ctx.strokeStyle = color + "66";
    ctx.lineWidth = 33;
    ctx.stroke();
  }
  ctx.strokeStyle = "#080915";
  ctx.lineWidth = 26;
  ctx.stroke();
  ctx.strokeStyle = color;
  ctx.lineWidth = 21;
  ctx.stroke();
  ctx.strokeStyle = player.boosting ? "#ffffffb0" : "#ffffff54";
  ctx.lineWidth = 5;
  ctx.setLineDash([9, 15]);
  ctx.lineDashOffset = (tailAt / pathScale) % 24;
  ctx.stroke();
  ctx.setLineDash([]);
  const turn = player.angle - from.angle;
  const angle = from.angle + Math.atan2(Math.sin(turn), Math.cos(turn)) * mix;
  for (const side of [-1, 1]) {
    const eyeX = headX + Math.cos(angle + side * .75) * 8;
    const eyeY = headY + Math.sin(angle + side * .75) * 8;
    ctx.fillStyle = "white";
    ctx.beginPath(); ctx.arc(eyeX, eyeY, 4, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = "#172332";
    ctx.beginPath();
    ctx.arc(eyeX + Math.cos(angle) * 1.5,
      eyeY + Math.sin(angle) * 1.5, 2, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.font = "650 13px system-ui";
  ctx.textAlign = "center";
  ctx.fillStyle = "white";
  ctx.fillText(player.name, headX, headY - 25);
}

function draw(now) {
  requestAnimationFrame(draw);
  if (!myID) return;
  const pair = renderFrames(now - renderDelay);
  if (!pair) return;
  const width = innerWidth;
  const height = innerHeight;
  const nextMe = pair.to.players.get(myID);
  const me = nextMe && snakeAt(pair.from.players.get(myID), nextMe, pair.mix);
  if (me) {
    camera.x = me.head[0] / pathScale;
    camera.y = me.head[1] / pathScale;
  }
  const left = camera.x - width / 2;
  const top = camera.y - height / 2;
  const right = left + width;
  const bottom = top + height;
  ctx.save();
  ctx.translate(-left, -top);
  drawArena(left, top, width, height);
  drawFood(left - 30, top - 30, right + 30, bottom + 30);

  for (const player of pair.to.players.values()) {
    if (player.id === myID) continue;
    const old = pair.from.players.get(player.id);
    const previous = old?.bounds ?? player.bounds;
    const bounds = player.bounds;
    if (Math.max(bounds[2], previous[2]) < (left - 40) * pathScale ||
        Math.min(bounds[0], previous[0]) > (right + 40) * pathScale ||
        Math.max(bounds[3], previous[3]) < (top - 40) * pathScale ||
        Math.min(bounds[1], previous[1]) > (bottom + 40) * pathScale) continue;
    drawSnake(snakeAt(old, player, pair.mix));
  }
  if (me) drawSnake(me);
  ctx.restore();
}

$("refresh").addEventListener("click", loadRooms);
$("is-private").addEventListener("change", (event) => {
  $("new-password").disabled = !event.target.checked;
  $("new-password").required = event.target.checked;
});
$("join-form").addEventListener("submit", (event) => {
  event.preventDefault();
  joinRoom($("room-code").value.trim(), $("join-password").value,
    "Private room", true);
});
$("create-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (!playerName()) return;
  const isPrivate = $("is-private").checked;
  const name = $("new-room-name").value.trim();
  const password = isPrivate ? $("new-password").value : "";
  const button = event.currentTarget.querySelector("button[type=submit]");
  if (button.disabled) return;
  button.disabled = true;
  try {
    const response = await fetch("/api/rooms/create", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, private: isPrivate, password,
        botCount: $("bot-count").valueAsNumber,
        arenaSize: $("arena-size").valueAsNumber }),
    });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error);
    joinRoom(result.id, password, name, isPrivate);
  } catch (error) {
    showMessage(error.message || "Could not create room.");
  } finally {
    button.disabled = false;
  }
});
$("leave").addEventListener("click", () => {
  currentRoom = "";
  if (socket) socket.close();
});
$("copy-code").addEventListener("click", async () => {
  await navigator.clipboard.writeText(currentRoom);
  $("copy-code").textContent = "Copied";
  setTimeout(() => { $("copy-code").textContent = "Copy code"; }, 1500);
});
function aimAt(dx, dy) {
  if (dx * dx + dy * dy >= 10 * 10) pointerAngle = Math.atan2(dy, dx);
}

canvas.addEventListener("pointermove", (event) => {
  if (event.pointerId === steerTouch?.id) {
    aimAt(event.clientX - steerTouch.x, event.clientY - steerTouch.y);
  } else if (event.pointerType === "mouse" && !steerTouch) {
    aimAt(event.clientX - innerWidth / 2, event.clientY - innerHeight / 2);
  }
});
canvas.addEventListener("pointerdown", (event) => {
  if (!myID || (event.button !== 0 && event.button !== 2)) return;
  if (event.pointerType === "mouse" && !steerTouch) {
    pointerBoost = true;
    aimAt(event.clientX - innerWidth / 2, event.clientY - innerHeight / 2);
  } else if (!steerTouch) {
    steerTouch = { id: event.pointerId, x: event.clientX, y: event.clientY };
  } else {
    return;
  }
  canvas.setPointerCapture(event.pointerId);
  sendInput();
});
canvas.addEventListener("contextmenu", (event) => {
  if (myID) event.preventDefault();
});
function stopPointer(event) {
  if (event.pointerId === steerTouch?.id) steerTouch = null;
  if (event.pointerType === "mouse") pointerBoost = false;
  sendInput();
}
canvas.addEventListener("pointerup", stopPointer);
canvas.addEventListener("lostpointercapture", stopPointer);
canvas.addEventListener("pointercancel", stopPointer);
$("boost").addEventListener("pointerdown", (event) => {
  if (event.button !== 0 || boostPointer !== null) return;
  event.preventDefault();
  boostPointer = event.pointerId;
  event.currentTarget.setPointerCapture(event.pointerId);
  sendInput();
});
function stopButtonBoost(event) {
  if (event.pointerId !== boostPointer) return;
  boostPointer = null;
  sendInput();
}
for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) {
  $("boost").addEventListener(event, stopButtonBoost);
}
window.addEventListener("keydown", (event) => {
  if (!myID || event.metaKey || event.ctrlKey || event.altKey ||
      (event.code === "Space" && event.target.tagName === "BUTTON" &&
        event.target !== $("boost"))) return;
  const turning = turnKeys.has(event.code);
  if (!turning && !boostKeys.includes(event.code)) return;
  event.preventDefault();
  if (event.repeat) return;
  if (turning) pointerAngle = null;
  pressed.add(event.code);
  sendInput();
});
window.addEventListener("keyup", (event) => {
  if (pressed.delete(event.code)) sendInput();
});
window.addEventListener("blur", () => {
  pressed.clear();
  boostPointer = null;
  pointerBoost = false;
  steerTouch = null;
  pointerAngle = null;
  sendInput();
});
window.addEventListener("resize", resize);
resize();
requestAnimationFrame(draw);
loadRooms();
