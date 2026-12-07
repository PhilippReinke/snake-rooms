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
const mapView = $("map-view");
const mapCtx = mapView.getContext("2d");
let nextMapUpdate = 0;

const pellets = colors.slice(0, 8).map((color) => {
  const sprite = document.createElement("canvas");
  sprite.width = sprite.height = 40;
  const paint = sprite.getContext("2d");
  const glow = paint.createRadialGradient(20, 20, 0, 20, 20, 20);
  glow.addColorStop(0, "#fff");
  glow.addColorStop(.19, color);
  glow.addColorStop(.34, color + "70");
  glow.addColorStop(1, color + "00");
  paint.fillStyle = glow;
  paint.fillRect(0, 0, 40, 40);
  return sprite;
});

let socket = null;
let myID = "";
let state = { players: [], food: [] };
let frames = [];
const camera = { x: 0, y: 0 };
let pointer = { x: 0, y: 0 };
let steering = "pointer";
let steeringAngle = null;
let lastInputAt = -Infinity;
const pressed = new Set();
const turnKeys = new Map([
  ["ArrowLeft", -1], ["KeyA", -1], ["ArrowRight", 1], ["KeyD", 1],
]);
const turnRate = 3.2;
const turnNudge = Math.PI / 18;
let lastTurnAt = 0;
let pointerBoost = false;
let buttonBoost = false;
const boostKeys = new Set(["ArrowUp", "KeyW", "ShiftLeft", "ShiftRight"]);
let currentRoom = "";
let inputTimer = null;
let lastBoard = 0;
let crashUntil = 0;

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
  try {
    const response = await fetch("/api/rooms");
    if (!response.ok) throw new Error("Could not load rooms");
    const rooms = await response.json();
    const list = $("room-list");
    list.replaceChildren();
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
      const button = document.createElement("button");
      button.textContent = room.players >= 24 ? "Full" : "Play";
      button.disabled = room.players >= 24;
      button.addEventListener("click", () => {
        joinRoom(room.id, "", room.name, false);
      });
      row.append(details, button);
      list.append(row);
    }
    if (!rooms.length) {
      list.textContent = "No public rooms yet.";
      list.className = "room-list empty";
    } else {
      list.className = "room-list";
    }
  } catch (error) {
    showMessage(error.message);
  }
}

function joinRoom(id, password, title, isPrivate) {
  const name = playerName();
  if (!name) return;
  if (socket) socket.close();
  showMessage("Connecting…");
  currentRoom = id;
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  const ws = new WebSocket(`${scheme}//${location.host}/ws`);
  socket = ws;
  let joined = false;
  let roomFood = [];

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
      camera.x = camera.y = arenaSize / 2;
      state = { players: [], food: [] };
      frames = [];
      nextMapUpdate = 0;
      lastBoard = -Infinity;
      crashUntil = 0;
      mapCtx.clearRect(0, 0, mapView.width, mapView.height);
      pressed.clear();
      pointerBoost = false;
      buttonBoost = false;
      steering = "pointer";
      steeringAngle = null;
      pointer = { x: 0, y: 0 };
      $("room-title").textContent = title;
      $("menu").classList.add("hidden");
      $("hud").classList.remove("hidden");
      $("share").classList.toggle("hidden", !isPrivate);
      $("share-code").textContent = id;
      history.replaceState(null, "", `?room=${id}`);
      showMessage("");
      inputTimer = setInterval(sendInput, 33);
    } else if (message.type === "food") {
      roomFood = message.food;
    } else if (message.type === "state") {
      const previousLife = state.players.find((player) => player.id === myID)?.life;
      message.food = roomFood;
      state = message;
      const now = performance.now();
      const me = state.players.find((player) => player.id === myID);
      if (me && previousLife !== undefined && me.life !== previousLife) {
        steeringAngle = null;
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
        const expected = last.at + (message.tick - last.state.tick) * 1000 / 30;
        const drift = now - expected;
        if (Math.abs(drift) < 200) {
          at = expected + drift * .03;
        } else {
          frames = [];
        }
      }
      frames.push({ state: message, at,
        players: new Map(message.players.map((p) => [p.id, p])) });
      if (frames.length > 8) frames.shift();
      if (performance.now() - lastBoard > 500) updateBoard();
    }
  });
  ws.addEventListener("close", () => {
    if (socket !== ws) return;
    socket = null;
    myID = "";
    clearInterval(inputTimer);
    inputTimer = null;
    if (joined) {
      $("hud").classList.add("hidden");
      $("share").classList.add("hidden");
      $("menu").classList.remove("hidden");
      showMessage("Disconnected from the room.");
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

function advanceTurn(now) {
  const elapsed = Math.min(50, now - lastTurnAt) / 1000;
  lastTurnAt = now;
  if (steering !== "turn") return;
  steeringAngle ??= state.players.find((p) => p.id === myID)?.angle ?? null;
  if (steeringAngle === null) return;
  const direction = Number(pressed.has("ArrowRight") || pressed.has("KeyD")) -
    Number(pressed.has("ArrowLeft") || pressed.has("KeyA"));
  steeringAngle += direction * turnRate * elapsed;
}

function sendInput() {
  if (!socket || socket.readyState !== WebSocket.OPEN || !myID) return;
  lastInputAt = performance.now();
  advanceTurn(lastInputAt);
  if (steering === "pointer" &&
      Math.hypot(pointer.x, pointer.y) >= 8) {
    steeringAngle = Math.atan2(pointer.y, pointer.x);
  }
  socket.send(JSON.stringify({
    type: "input", angle: steeringAngle,
    boost: pointerBoost || buttonBoost ||
      [...boostKeys].some((code) => pressed.has(code)),
  }));
}

function drawMinimap() {
  const size = mapView.width;
  // Leave enough space to show a whole marker at the arena boundary.
  const pad = 12;
  const scale = (size - 2 * pad) / arenaSize;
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
    me.body.length > state.boostFloor ? "Boost ready" : "Eat to recharge";
  if ($("boost-status").textContent === status) return;
  $("boost-status").textContent = status;
  button.setAttribute("aria-pressed", String(me.boosting));
}

function updateBoard() {
  lastBoard = performance.now();
  const players = [...state.players].sort(
    (a, b) => b.body.length - a.body.length,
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
    score.textContent = player.body.length;
    row.append(name, score);
    board.append(row);
  }
  const me = state.players.find((player) => player.id === myID);
  const length = me ? `Length ${me.body.length}` : "";
  $("score").textContent = lastBoard < crashUntil ? `Crashed · ${length}` : length;
}

function resize() {
  const pixelBudget = Math.sqrt(5_000_000 / (innerWidth * innerHeight));
  const dpr = Math.min(devicePixelRatio || 1, 1.5, pixelBudget);
  canvas.width = Math.round(innerWidth * dpr);
  canvas.height = Math.round(innerHeight * dpr);
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
}

function renderFrames(target) {
  if (!frames.length) return null;
  const index = frames.findIndex((frame) => frame.at > target);
  if (frames.length === 1 || index === 0) {
    return { from: frames[0], to: frames[0], mix: 1 };
  }
  const end = index < 0 ? frames.length - 1 : index;
  const from = frames[end - 1];
  const to = frames[end];
  const span = Math.max(1, to.at - from.at);
  // Bridge at most one missed tick. Stop predicting during a longer stall.
  const elapsed = Math.min(target - from.at, span + 1000 / 30);
  const mix = Math.max(0, elapsed / span);
  return { from, to, mix };
}

function pointX(body, oldBody, index, mix) {
  const point = body[index];
  if (!oldBody) return point[0];
  const old = oldBody[Math.min(index, oldBody.length - 1)];
  return old[0] + (point[0] - old[0]) * mix;
}

function pointY(body, oldBody, index, mix) {
  const point = body[index];
  if (!oldBody) return point[1];
  const old = oldBody[Math.min(index, oldBody.length - 1)];
  return old[1] + (point[1] - old[1]) * mix;
}

function previousBody(pair, player) {
  const old = pair.from.players.get(player.id);
  if (!old || old.life !== player.life) return null;
  const dx = player.body[0][0] - old.body[0][0];
  const dy = player.body[0][1] - old.body[0][1];
  return dx * dx + dy * dy > 120 * 120 ? null : old.body;
}

function draw(now) {
  requestAnimationFrame(draw);
  if (!myID) return;
  const width = innerWidth;
  const height = innerHeight;
  ctx.clearRect(0, 0, width, height);
  const local = renderFrames(now - 40);
  const remote = renderFrames(now - 75);
  const me = local && local.to.players.get(myID);
  if (me && me.body.length) {
    const oldBody = previousBody(local, me);
    camera.x = pointX(me.body, oldBody, 0, local.mix);
    camera.y = pointY(me.body, oldBody, 0, local.mix);
  }
  ctx.save();
  ctx.translate(width / 2 - camera.x, height / 2 - camera.y);

  const radius = arenaSize / 2;
  ctx.beginPath();
  ctx.arc(radius, radius, radius, 0, Math.PI * 2);
  ctx.fillStyle = "#111327";
  ctx.fill();
  ctx.strokeStyle = "#bf8af9";
  ctx.lineWidth = 3;
  ctx.stroke();
  ctx.save();
  ctx.clip();
  const left = Math.max(0, Math.floor((camera.x - width / 2) / 48) * 48);
  const right = Math.min(arenaSize, camera.x + width / 2);
  const top = Math.max(0, Math.floor((camera.y - height / 2) / 48) * 48);
  const bottom = Math.min(arenaSize, camera.y + height / 2);
  ctx.fillStyle = "#666eae48";
  ctx.beginPath();
  for (let y = top; y <= bottom; y += 48) {
    for (let x = left; x <= right; x += 48) {
      ctx.rect(x - 1, y - 1, 2, 2);
    }
  }
  ctx.fill();
  ctx.restore();

  for (const food of local ? local.to.state.food : []) {
    if (food.x < camera.x - width / 2 - 20 ||
        food.x > camera.x + width / 2 + 20 ||
        food.y < camera.y - height / 2 - 20 ||
        food.y > camera.y + height / 2 + 20) continue;
    const color = Math.abs(food.x * 17 + food.y * 31) % pellets.length;
    const size = 26 + color * 2 + Math.min(20, (food.mass ?? 1) * 2 - 2);
    ctx.drawImage(pellets[color], food.x - size / 2, food.y - size / 2,
      size, size);
  }

  const players = remote ? remote.to.state.players.filter(
    (player) => player.id !== myID,
  ) : [];
  if (me) players.push(me);
  for (const player of players) {
    const pair = player === me ? local : remote;
    const body = player.body;
    if (!body.length) continue;
    const oldBody = previousBody(pair, player);
    const headX = pointX(body, oldBody, 0, pair.mix);
    const headY = pointY(body, oldBody, 0, pair.mix);
    const viewX = width / 2 + 48;
    const viewY = height / 2 + 48;
    if (!body.some((_, i) =>
      Math.abs(pointX(body, oldBody, i, pair.mix) - camera.x) < viewX &&
      Math.abs(pointY(body, oldBody, i, pair.mix) - camera.y) < viewY,
    )) continue;
    ctx.beginPath();
    const tailIndex = body.length - 1;
    ctx.moveTo(pointX(body, oldBody, tailIndex, pair.mix),
      pointY(body, oldBody, tailIndex, pair.mix));
    for (let i = body.length - 2; i >= 0; i--) {
      ctx.lineTo(pointX(body, oldBody, i, pair.mix),
        pointY(body, oldBody, i, pair.mix));
    }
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
    ctx.stroke();
    ctx.setLineDash([]);
    const old = pair.from.players.get(player.id);
    let angle = player.angle;
    if (oldBody) {
      const turn = angle - old.angle;
      angle = old.angle +
        Math.atan2(Math.sin(turn), Math.cos(turn)) * pair.mix;
    }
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
  }
});
$("leave").addEventListener("click", () => {
  if (socket) socket.close();
  history.replaceState(null, "", location.pathname);
});
$("copy-code").addEventListener("click", async () => {
  await navigator.clipboard.writeText(currentRoom);
  $("copy-code").textContent = "Copied";
  setTimeout(() => { $("copy-code").textContent = "Copy code"; }, 1500);
});
canvas.addEventListener("pointermove", (event) => {
  steering = "pointer";
  pointer.x = event.clientX - innerWidth / 2;
  pointer.y = event.clientY - innerHeight / 2;
  if (performance.now() - lastInputAt >= 16) sendInput();
});
canvas.addEventListener("pointerdown", (event) => {
  steering = "pointer";
  pointerBoost = event.pointerType !== "touch" &&
    (event.button === 0 || event.button === 2);
  pointer.x = event.clientX - innerWidth / 2;
  pointer.y = event.clientY - innerHeight / 2;
  canvas.setPointerCapture(event.pointerId);
  sendInput();
});
canvas.addEventListener("contextmenu", (event) => {
  if (myID) event.preventDefault();
});
function stopPointerBoost() {
  pointerBoost = false;
  sendInput();
}
canvas.addEventListener("pointerup", stopPointerBoost);
canvas.addEventListener("lostpointercapture", stopPointerBoost);
canvas.addEventListener("pointercancel", stopPointerBoost);
$("boost").addEventListener("pointerdown", (event) => {
  if (event.button !== 0) return;
  event.preventDefault();
  buttonBoost = true;
  event.currentTarget.setPointerCapture(event.pointerId);
  sendInput();
});
function stopButtonBoost() {
  buttonBoost = false;
  sendInput();
}
for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) {
  $("boost").addEventListener(event, stopButtonBoost);
}
window.addEventListener("keydown", (event) => {
  if (!$("menu").classList.contains("hidden")) return;
  if (turnKeys.has(event.code)) {
    event.preventDefault();
    if (event.repeat) return;
    advanceTurn(performance.now());
    const direction = turnKeys.get(event.code);
    const turningSameWay = [...pressed].some(
      (code) => turnKeys.get(code) === direction,
    );
    if (steering !== "turn") {
      steeringAngle = state.players.find((p) => p.id === myID)?.angle ??
        steeringAngle;
      steering = "turn";
    }
    if (steeringAngle !== null && !turningSameWay) {
      steeringAngle += direction * turnNudge;
    }
    pressed.add(event.code);
  } else if (boostKeys.has(event.code)) {
    pressed.add(event.code);
  } else return;
  event.preventDefault();
  if (!event.repeat) sendInput();
});
window.addEventListener("keyup", (event) => {
  if (turnKeys.has(event.code)) advanceTurn(performance.now());
  if (pressed.delete(event.code)) sendInput();
});
window.addEventListener("blur", () => {
  pressed.clear();
  buttonBoost = false;
  pointerBoost = false;
  sendInput();
});
window.addEventListener("resize", resize);
resize();
requestAnimationFrame(draw);
loadRooms();
