'use strict';

const byId = (id) => document.getElementById(id);
const key = ({x, y}) => x + ',' + y;
const colors = ['#13625b','#395787','#905022','#7c4669','#324f3b','#5c516f','#4d646b','#873d35'];
const int = (value) => Number.isInteger(value);
const limit = (value, min, max) => int(value) && value >= min && value <= max;
const named = (value) => typeof value === 'string' && /^[A-Za-z0-9._-]{1,48}$/.test(value);
const message = (value, tone = '') => {
  byId('status').textContent = value;
  byId('status').dataset.tone = tone;
};

let scene = null;
let result = null;
let pendingRequest = null;
let selected = null;
let timer = null;
let tick = 0;
let needsReplan = false;
let cells = [];
let renderedShape = '';

function shape(raw) {
  if (!raw || raw.version !== 1 || !limit(raw.width, 1, 32) ||
      !limit(raw.height, 1, 32) || !limit(raw.horizon, 1, 256)) {
    throw new Error('Expected a version 1 scenario with 1–32 rows and columns and a horizon of 1–256 ticks.');
  }
  const inside = (pt) => pt && limit(pt.x, 0, raw.width - 1) && limit(pt.y, 0, raw.height - 1);
  const cells = raw.width * raw.height;
  for (const [field, max] of [['walls',cells],['chargers',cells],['blocks',512],['robots',8],['tasks',32]]) {
    raw[field] ??= [];
    if (!Array.isArray(raw[field]) || raw[field].length > max) {
      throw new Error('Invalid or oversized ' + field + ' list.');
    }
  }
  if (!raw.walls.every(inside) || !raw.chargers.every(inside) ||
      !raw.robots.every((r) => r && named(r.id) && inside(r.start) && limit(r.capacity, 1, 96) && limit(r.battery, 0, r.capacity)) ||
      !raw.tasks.every((t) => t && named(t.id) && inside(t.pickup) && inside(t.drop) && (t.robot === undefined || t.robot === '' || named(t.robot))) ||
      !raw.blocks.every((b) => b && inside(b.cell) && limit(b.from, 0, raw.horizon) && limit(b.until, b.from + 1, raw.horizon + 1))) {
    throw new Error('The scenario contains an invalid cell, identifier, battery, or closure window.');
  }
  if (new Set(raw.robots.map((r) => r.id)).size !== raw.robots.length ||
      new Set(raw.tasks.map((t) => t.id)).size !== raw.tasks.length) {
    throw new Error('Robot and task identifiers must each be unique.');
  }
  return raw;
}

function stop() {
  if (timer !== null) {
    clearInterval(timer);
    timer = null;
  }
}

function haltPlan() {
  stop();
  if (pendingRequest) {
    pendingRequest.abort();
    pendingRequest = null;
  }
  result = null;
  tick = 0;
  selected = null;
  needsReplan = false;
}

function loadScene(raw, notice) {
  const parsed = shape(raw);
  haltPlan();
  scene = parsed;
  const form = byId('layout-form');
  for (const field of ['width','height','horizon']) form.elements[field].value = scene[field];
  byId('closure-from').value = 0;
  byId('closure-until').value = Math.min(12, scene.horizon + 1);
  message(notice);
  refresh();
}

function stepsAt(route, t = tick) {
  return route.steps[Math.min(t, route.steps.length - 1)];
}

function fleetStates() {
  const routes = new Map((result?.routes ?? []).map((route) => [route.robot, route]));
  return scene.robots.map((robot, index) => {
    const route = routes.get(robot.id);
    const now = route ? stepsAt(route) : {cell: robot.start,battery: robot.battery,progress: 0};
    const active = route?.tasks?.[Math.floor(now.progress/2)];
    return {robot,index,route,now,active,carrying: Boolean(now.progress % 2)};
  });
}

function completedTasks(fleet) {
  const complete = new Set();
  for (const item of fleet) {
    for (const id of item.route?.tasks?.slice(0, Math.floor(item.now.progress/2)) ?? []) complete.add(id);
  }
  return complete;
}

function item(title, details, label, remove) {
  const li = document.createElement('li');
  const body = document.createElement('div');
  const titleEl = document.createElement('strong');
  const detailsEl = document.createElement('small');
  titleEl.textContent = title;
  detailsEl.textContent = details;
  body.append(titleEl,detailsEl);
  const action = document.createElement('button');
  action.type = 'button';
  action.textContent = 'Remove';
  action.setAttribute('aria-label', label);
  action.addEventListener('click', remove);
  li.append(body,action);
  return li;
}

function refreshLists(fleet, complete) {
  byId('robots').replaceChildren(...fleet.map(({robot, now, active, carrying, route}) => {
    const charge = route?.charges?.find((period) => period.until > tick);
    const schedule = charge ? ` · Charger ${key(charge.cell)} at tick ${charge.from}` : '';
    return item(robot.id, `Cell ${key(now.cell)} · Battery ${now.battery}/${robot.capacity}` +
      (active ? ' · ' + (carrying ? 'Carrying ' : 'Next ') + active : '') + schedule,
      'Remove robot ' + robot.id, () => {
        haltPlan();
        scene.robots = scene.robots.filter((r) => r.id !== robot.id);
        scene.tasks = scene.tasks.filter((task) => task.robot !== robot.id || !task.carried)
          .map(({robot: pin, ...rest}) => pin && pin !== robot.id ? {robot: pin,...rest} : rest);
        message('Robot removed. Review any newly unassigned tasks before planning.');
        refresh();
      });
  }));
  byId('jobs').replaceChildren(...scene.tasks.map((task) =>
    item(task.id, `${key(task.pickup)} → ${key(task.drop)}` +
      (task.robot ? ' · ' + task.robot : '') + (complete.has(task.id) ? ' · Delivered' : ''),
      'Remove delivery ' + task.id, () => {
        haltPlan();
        scene.tasks = scene.tasks.filter((t) => t.id !== task.id);
        message('Delivery removed.');
        refresh();
      })));
  byId('closures').replaceChildren(...scene.blocks.map((block) =>
    item(key(block.cell), `Ticks ${block.from}–${block.until - 1}`, 'Remove closure ' + key(block.cell), () => {
      scene.blocks = scene.blocks.filter((b) => b !== block);
      editedClosure();
    })));
  const choose = byId('task-form').elements.robot;
  const previous = choose.value;
  choose.replaceChildren(new Option('Automatic',''));
  for (const robot of scene.robots) choose.append(new Option(robot.id,robot.id));
  choose.value = [...choose.options].some((option) => option.value === previous) ? previous : '';
}

function renderMap(fleet, complete) {
  const walls = new Set(scene.walls.map(key));
  const chargers = new Set(scene.chargers.map(key));
  const blocked = new Set(scene.blocks.filter((b) => b.from <= tick && tick < b.until).map((b) => key(b.cell)));
  const pickups = new Set(scene.tasks.filter((t) => !complete.has(t.id)).map((t) => key(t.pickup)));
  const drops = new Set(scene.tasks.filter((t) => !complete.has(t.id)).map((t) => key(t.drop)));
  const locations = new Map(fleet.map((s) => [key(s.now.cell),s]));
  const trails = new Set();
  if (result && !needsReplan) {
    const routes = selected ? result.routes.filter((r) => r.robot === selected) : result.routes;
    for (const r of routes) for (const step of r.steps) trails.add(key(step.cell));
  }
  const map = byId('map');
  const size = scene.width + 'x' + scene.height;
  if (renderedShape !== size) {
    renderedShape = size;
    map.style.setProperty('--width', scene.width);
    map.style.setProperty('--height', scene.height);
    cells = [];
    for (let y = 0; y < scene.height; y++) {
      for (let x = 0; x < scene.width; x++) {
        const btn = document.createElement('button');
        btn.type = 'button';
        const cell = {x,y};
        btn.dataset.cell = key(cell);
        btn.addEventListener('click', () => selectCell(cell));
        cells.push({btn,cell});
      }
    }
    map.replaceChildren(...cells.map((element) => element.btn));
  }
  for (const {btn,cell} of cells) {
    const loc = key(cell);
    const robot = locations.get(loc);
    const type = walls.has(loc) ? 'wall' : blocked.has(loc) ? 'obstacle' :
      chargers.has(loc) ? 'charger' : pickups.has(loc) ? 'pickup' : drops.has(loc) ? 'drop' : '';
    btn.className = 'cell ' + type + (trails.has(loc) ? ' route' : '');
    const description = [`Cell ${cell.x}, ${cell.y}`,type,robot ? robot.robot.id + ', battery ' + robot.now.battery : '']
      .filter(Boolean).join(' · ');
    btn.setAttribute('aria-label', description);
    btn.title = description;
    btn.replaceChildren();
    if (robot) {
      const token = document.createElement('span');
      token.className = 'robot-token';
      token.textContent = String(robot.index + 1);
      token.style.setProperty('--robot', colors[robot.index % colors.length]);
      btn.append(token);
    } else {
      btn.textContent = {charger:'+',pickup:'P',drop:'D',obstacle:'×'}[type] ?? '';
    }
  }
}

function latestTick() {
  return result?.metrics.makespan ?? 0;
}

function refresh() {
  if (!scene) return;
  const fleet = fleetStates(), complete = completedTasks(fleet);
  renderMap(fleet, complete);
  refreshLists(fleet, complete);
  byId('count-robots').textContent = scene.robots.length;
  byId('count-tasks').textContent = scene.tasks.length - complete.size;
  byId('count-ticks').textContent = result ? latestTick() + ' ticks' : '—';
  byId('count-moves').textContent = result ? result.metrics.total_moves : '—';
  const canPlay = Boolean(result) && !needsReplan && !pendingRequest;
  byId('plan').disabled = !scene.robots.length || Boolean(pendingRequest);
  byId('replan').disabled = !result || Boolean(pendingRequest) || (!needsReplan && tick === 0);
  byId('reset').disabled = !canPlay || tick === 0;
  byId('back').disabled = !canPlay || tick === 0;
  byId('forward').disabled = !canPlay || tick >= latestTick();
  byId('play').disabled = !canPlay || latestTick() === 0;
  byId('play').textContent = timer === null ? 'Play' : 'Pause';
  const range = byId('tick');
  range.max = latestTick();
  range.value = tick;
  range.disabled = !canPlay || latestTick() === 0;
  byId('tick-status').textContent = `Tick ${tick}` + (result ? ' / ' + latestTick() : '');
}

function editedClosure() {
  stop();
  if (pendingRequest) {
    pendingRequest.abort();
    pendingRequest = null;
  }
  needsReplan = Boolean(result);
  message(result ? 'Closure changed. Replan from the current tick to continue.' : 'Closure changed.');
  refresh();
}

function selectCell(cell) {
  const loc = key(cell), mode = byId('mode').value;
  if (mode === 'inspect') {
    const hit = fleetStates().find(({now}) => key(now.cell) === loc);
    selected = hit && selected !== hit.robot.id ? hit.robot.id : null;
    message(hit ? `${hit.robot.id} at ${loc} · Battery ${hit.now.battery}/${hit.robot.capacity}` : 'Selected cell ' + loc + '.');
    refresh();
    return;
  }
  if (mode === 'obstacle') {
    if (scene.walls.some((p) => key(p) === loc)) return message('Choose a traversable cell.', 'error');
    const original = scene.blocks.find((block) => key(block.cell) === loc);
    if (original) {
      scene.blocks = scene.blocks.filter((entry) => entry !== original);
    } else {
      const from = Number(byId('closure-from').value), until = Number(byId('closure-until').value);
      if (!limit(from, 0, scene.horizon) || !limit(until, from + 1, scene.horizon + 1)) {
        return message('Choose a closure window within the current horizon.', 'error');
      }
      const occupied = fleetStates().some(({now}) => key(now.cell) === loc);
      if (occupied && from <= tick && tick < until) {
        return message('Start the closure after the current tick to leave the occupied cell valid.', 'error');
      }
      if (scene.blocks.length >= 512) return message('The closure list is full.', 'error');
      scene.blocks.push({cell,from,until});
    }
    editedClosure();
    return;
  }
  const target = mode === 'wall' ? 'walls' : 'chargers';
  const other = mode === 'wall' ? 'chargers' : 'walls';
  const exists = scene[target].some((p) => key(p) === loc);
  if (!exists && (scene[other].some((p) => key(p) === loc) ||
    mode === 'wall' && (scene.robots.some((r) => key(r.start) === loc) ||
      scene.tasks.some((t) => key(t.pickup) === loc || key(t.drop) === loc) ||
      scene.blocks.some((b) => key(b.cell) === loc)))) {
    return message('Clear the cell’s existing use before placing that feature.', 'error');
  }
  haltPlan();
  if (exists) scene[target] = scene[target].filter((p) => key(p) !== loc);
  else scene[target].push(cell);
  message(`${mode === 'wall' ? 'Wall' : 'Charger'} ${exists ? 'removed from' : 'placed at'} ${loc}.`);
  refresh();
}

function continuation() {
  const next = structuredClone(scene);
  const fleet = fleetStates();
  const complete = completedTasks(fleet);
  const carried = new Map(fleet.filter((item) => item.carrying && item.active)
    .map((item) => [item.active, item]));
  next.robots = next.robots.map((robot, index) => ({
    ...robot, start: fleet[index].now.cell, battery: fleet[index].now.battery
  }));
  next.tasks = next.tasks.filter((task) => !complete.has(task.id)).map((task) => {
    const holder = carried.get(task.id);
    return holder ? {...task, robot: holder.robot.id, pickup: holder.now.cell, carried: true} : task;
  });
  next.blocks = next.blocks.filter((block) => block.until > tick)
    .map((block) => ({cell: block.cell, from: Math.max(0, block.from - tick), until: block.until - tick}));
  return next;
}

async function solve(rebase) {
  if (!scene || !scene.robots.length) return;
  stop();
  if (pendingRequest) pendingRequest.abort();
  const controller = new AbortController();
  pendingRequest = controller;
  const before = tick;
  const model = rebase ? continuation() : structuredClone(scene);
  message(rebase ? `Replanning from tick ${before}…` : 'Searching for a collision-free plan…');
  refresh();
  try {
    const response = await fetch('/api/plan', {
      method: 'POST', headers: {'Content-Type':'application/json'},
      body: JSON.stringify(model), signal: controller.signal,
    });
    const data = await response.json();
    if (pendingRequest !== controller) return;
    if (!response.ok || data.status !== 'solved') {
      if (!rebase) {
        result = null;
        tick = 0;
      }
      if (rebase) needsReplan = true;
      return message(data.error ?? data.message ?? 'No verified route was returned.', 'error');
    }
    if (!Array.isArray(data.routes) || data.routes.length !== model.robots.length ||
        data.routes.some((route) => !Array.isArray(route.steps) || route.steps.length === 0)) {
      return message('The planner returned an incomplete route set.', 'error');
    }
    if (rebase) {
      scene = model;
      byId('closure-from').value = 0;
    }
    result = data;
    tick = 0;
    selected = null;
    needsReplan = false;
    const caveat = rebase ? `Replanned from tick ${before}. ` : '';
    message(caveat + `${data.routes.length} verified routes · ${data.metrics.charge_ticks} charging ticks · ${data.metrics.conflicts} conflicts examined.`);
  } catch (error) {
    if (pendingRequest === controller) message(error.message, 'error');
  } finally {
    if (pendingRequest === controller) {
      pendingRequest = null;
      refresh();
    }
  }
}

function stepTo(value) {
  tick = Math.min(latestTick(), Math.max(0, Number(value)));
  if (tick >= latestTick()) stop();
  refresh();
}

byId('plan').addEventListener('click', () => solve(false));
byId('replan').addEventListener('click', () => solve(true));
byId('tick').addEventListener('input', (event) => { stop(); stepTo(event.target.value); });
byId('reset').addEventListener('click', () => { stop(); stepTo(0); });
byId('back').addEventListener('click', () => { stop(); stepTo(tick - 1); });
byId('forward').addEventListener('click', () => { stop(); stepTo(tick + 1); });
byId('play').addEventListener('click', () => {
  if (timer !== null) {
    stop();
  } else {
    if (tick >= latestTick()) stepTo(0);
    timer = setInterval(() => stepTo(tick + 1), 320);
  }
  refresh();
});

const tabs = [...document.querySelectorAll('[role=tab]')];
function chooseTab(current) {
  for (const tab of tabs) {
    const chosen = tab === current;
    tab.setAttribute('aria-selected',String(chosen));
    tab.tabIndex = chosen ? 0 : -1;
    byId(tab.getAttribute('aria-controls')).hidden = !chosen;
  }
}
for (const tab of tabs) {
  tab.addEventListener('click', () => chooseTab(tab));
  tab.addEventListener('keydown',(event) => {
    const move = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0;
    if (!move) return;
    event.preventDefault();
    const next = tabs[(tabs.indexOf(tab) + move + tabs.length) % tabs.length];
    chooseTab(next);
    next.focus();
  });
}

byId('map').addEventListener('keydown', (event) => {
  const delta = {ArrowLeft:[-1,0],ArrowRight:[1,0],ArrowUp:[0,-1],ArrowDown:[0,1]}[event.key];
  if (!scene || !delta || !event.target.dataset.cell) return;
  event.preventDefault();
  const [x,y] = event.target.dataset.cell.split(',').map(Number);
  const nx = x + delta[0], ny = y + delta[1];
  if (limit(nx,0,scene.width-1) && limit(ny,0,scene.height-1)) cells[ny * scene.width + nx].btn.focus();
});

byId('robot-form').addEventListener('submit', (event) => {
  event.preventDefault();
  if (!scene) return;
  const fields = new FormData(event.currentTarget);
  const robot = {id: String(fields.get('id')).trim(), start:{x:Number(fields.get('x')),y:Number(fields.get('y'))},
    battery:Number(fields.get('battery')),capacity:Number(fields.get('capacity'))};
  if (scene.robots.some((r) => key(r.start) === key(robot.start)) || scene.walls.some((wall) => key(wall) === key(robot.start))) {
    return message('The start cell is occupied.', 'error');
  }
  try {
    shape({...scene,robots:[...scene.robots,robot]});
    haltPlan();
    scene.robots.push(robot);
    event.currentTarget.elements.id.value = '';
    message('Robot added.');
    refresh();
  } catch (error) { message(error.message, 'error'); }
});

byId('task-form').addEventListener('submit', (event) => {
  event.preventDefault();
  if (!scene) return;
  const fields = new FormData(event.currentTarget);
  const task = {id:String(fields.get('id')).trim(), pickup:{x:Number(fields.get('px')),y:Number(fields.get('py'))},
    drop:{x:Number(fields.get('dx')),y:Number(fields.get('dy'))}};
  if (fields.get('robot')) task.robot = String(fields.get('robot'));
  if (scene.walls.some((wall) => key(wall) === key(task.pickup) || key(wall) === key(task.drop))) {
    return message('Pickups and drops need traversable cells.', 'error');
  }
  try {
    shape({...scene,tasks:[...scene.tasks,task]});
    haltPlan();
    scene.tasks.push(task);
    event.currentTarget.elements.id.value = '';
    message('Delivery added.');
    refresh();
  } catch (error) { message(error.message, 'error'); }
});

byId('layout-form').addEventListener('submit', (event) => {
  event.preventDefault();
  if (!scene) return;
  const fields = new FormData(event.currentTarget);
  const raw = {...scene,width:Number(fields.get('width')),height:Number(fields.get('height')),horizon:Number(fields.get('horizon'))};
  try {
    loadScene(raw, 'Plan bounds updated.');
  } catch (error) { message(error.message, 'error'); }
});

byId('import').addEventListener('change', async (event) => {
  const field = event.currentTarget;
  const file = field.files[0];
  if (!file) return;
  try {
    if (file.size > 96 * 1024) throw new Error('Scenario files are limited to 96 KiB.');
    loadScene(JSON.parse(await file.text()), 'Scenario imported. Plan routes to begin.');
  } catch (error) {
    message(error.message, 'error');
  } finally {
    field.value = '';
  }
});
byId('export').addEventListener('click', () => {
  if (!scene) return;
  const blob = new Blob([JSON.stringify(scene,null,2) + '\n'],{type:'application/json'});
  const href = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = href;
  link.download = 'aislecourse-scenario.json';
  link.click();
  setTimeout(() => URL.revokeObjectURL(href),1000);
});

fetch('/api/scenario').then((response) => {
  if (!response.ok) throw new Error('The sample scenario could not load.');
  return response.json();
}).then((scenario) => {
  if (!scene) loadScene(scenario, 'Edit the floor or plan routes for the sample warehouse.');
}).catch((error) => {
  if (!scene) message(error.message, 'error');
});
