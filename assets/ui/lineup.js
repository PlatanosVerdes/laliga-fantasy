import {html, render, useState, useEffect, useRef, panel} from './lib.js';
import {ApiFace, ShieldMark} from './components.js';
import {getJSON, postJSON, useStamp} from './api.js';
import {dec, mny, whenShort, health, xClass, startPill} from './format.js';

// The lineup editor: the saved eleven from /api/lineup on a pitch, the bench beside it, drag
// and drop (or lift and tap on a touchscreen), formations, the best eleven the server worked out,
// and Guardar through the same POST /api/lineup.

const LINE_ORDER = ['striker', 'midfield', 'defender', 'goalkeeper'];   // top to bottom
const LINE_LABEL = {goalkeeper: 'POR', defender: 'DEF', midfield: 'MED', striker: 'DEL'};
const LINE_POS = {goalkeeper: 1, defender: 2, midfield: 3, striker: 4};
const POS_LINE = {1: 'goalkeeper', 2: 'defender', 3: 'midfield', 4: 'striker'};

// While a player is held, the page says where he may land: his own line, and the bench when he
// comes from the pitch. Kept on <body> so the drag never re-renders the node being dragged.
function marking(moving) {
  const data = document.body.dataset;
  if (moving) { data.dropLine = POS_LINE[moving.pos] || ''; data.dropFrom = moving.from; return; }
  delete data.dropLine; delete data.dropFrom;
  document.querySelectorAll('.drop-target').forEach((node) => node.classList.remove('drop-target'));
}
const fits = (moving, where) => where.bench ? moving.from !== 'bench'
  : LINE_POS[where.line] === moving.pos
    && !(moving.from === 'pitch' && moving.line === where.line && moving.index === where.index);
const LINE_WORD = {goalkeeper: ['portero', 'porteros'], defender: ['defensa', 'defensas'],
  midfield: ['medio', 'medios'], striker: ['delantero', 'delanteros']};
const POS_WORD = {1: 'portero', 2: 'defensa', 3: 'medio', 4: 'delantero'};
// Only a confirmed absence keeps a starter from scoring; a doubt or a knock still plays.
const cannotPlay = (p) => !!p && (p.available === false || (health(p) || {}).ring === 'out');

// How a reserve stands for selling: the hold rule first, then what is already on the table.
function sellState(p) {
  if (p.sale_locked && p.hold_until) return `🔒 hasta ${whenShort(p.hold_until)}`;
  if (p.best_offer) return `oferta de ${mny(p.best_offer)}`;
  if (p.listed_for) return `en venta por ${mny(p.listed_for)}`;
  return 'se puede vender';
}

// A matchday score coloured like the player sheet's week tiles; a dot while his match is on.
const ptsClass = (n) => n < 0 ? 'pts-rd' : n >= 8 ? 'pts-g' : n >= 4 ? 'pts-bl' : 'pts-br';
const LivePts = ({m}) => html`<span class=${'tok-live ' + ptsClass(m.points)}>${m.playing ? html`<span class="ldot"></span>` : null}${dec(m.points, 0)} <small>pts</small></span>`;

const Starts = ({p}) => p.start_probability == null ? null
  : html`<span class=${'tok-start ' + startPill(p.start_probability)} data-tip="probabilidad de ser titular">${Math.round(p.start_probability)} %</span>`;

// A drag lives while drag/dragover keep firing, even held still; a phone can lose its dragend.
const DRAG_QUIET = 1000, DRAG_GIVE_UP = 5000;

const asShield = (p) => ({shielded: p.shielded, shielded_when: p.shielded_until ? whenShort(p.shielded_until) : ''});

function Lineup() {
  const stamp = useStamp();
  const [, setTick] = useState(0);
  const redraw = () => setTick((n) => n + 1);
  const st = useRef({state: null, dirty: false, failed: false, lifted: null, dragged: null,
    lastDrag: 0, watch: null, justDragged: false, status: '', warn: false, saving: false}).current;

  const load = async () => {
    try { st.state = await getJSON('/api/lineup'); st.failed = false; } catch (e) { st.failed = true; }
    st.dirty = false; st.status = ''; st.lifted = null; marking(null);
    redraw();
  };
  // A rebuild must not throw away unsaved changes: the pitch is reloaded only when clean.
  useEffect(() => { if (!st.state || !st.dirty) load(); }, [stamp]);
  const endDrag = () => {
    clearInterval(st.watch); st.watch = null;
    document.querySelectorAll('#pitch .dragging, #bench .dragging').forEach((node) => node.classList.remove('dragging'));
    st.dragged = null;
    marking(null);
    if (st.lifted) marking(st.lifted);
  };
  const quiet = (ms) => Date.now() - st.lastDrag > ms;
  useEffect(() => {
    const alive = () => { st.lastDrag = Date.now(); };
    // Phones cancel the pointer as the drag starts, so these only end a drag that went quiet.
    const settle = () => {
      if (st.dragged) setTimeout(() => { if (st.dragged && quiet(DRAG_QUIET)) endDrag(); else settle(); }, DRAG_QUIET + 200);
    };
    const away = () => { if (st.dragged) endDrag(); };
    const hidden = () => { if (document.hidden) away(); };
    // No click happens mid-drag, so any click ends one; outside the pitch it also drops a lifted player.
    const click = (e) => {
      away();
      if (st.lifted && !(e.target.closest && e.target.closest('.pitch, .bench'))) {
        st.lifted = null; st.status = ''; marking(null); redraw();
      }
    };
    const on = [['drag', alive], ['dragover', alive], ['pointerup', settle], ['pointercancel', settle],
      ['touchend', settle], ['touchcancel', settle], ['visibilitychange', hidden], ['click', click]];
    on.forEach(([kind, run]) => document.addEventListener(kind, run, true));
    addEventListener('blur', away);
    return () => {
      on.forEach(([kind, run]) => document.removeEventListener(kind, run, true));
      removeEventListener('blur', away);
      endDrag(); marking(null);
    };
  }, []);

  if (st.failed) return html`<${Frame} st=${st}><div class="pitch" id="pitch"><p class="slot empty" style="width:auto">Solo disponible en la version servida</p></div><//>`;
  const s = st.state;
  if (!s) return html`<${Frame} st=${st}><div class="pitch" id="pitch"></div><//>`;

  const flash = (message) => {
    st.status = message; st.warn = true; redraw();
    setTimeout(() => { st.warn = false; st.status = ''; redraw(); }, 2600);
  };
  const takeFrom = (source) => {
    if (source.from === 'bench') {
      const i = s.bench.findIndex((p) => p && String(p.id) === String(source.id));
      return i < 0 ? null : s.bench.splice(i, 1)[0];
    }
    const arr = s.lines[source.line];
    const player = arr[source.index]; arr[source.index] = null;
    return player;
  };
  const dropOnSlot = (moving, line, index) => {
    if (moving.from === 'pitch' && moving.line === line && moving.index === index) return;
    const target = s.lines[line][index] || null;
    const player = takeFrom(moving);
    if (!player) return;
    // A line takes only its own position.
    if (player.position_id !== LINE_POS[line]) {
      if (moving.from === 'bench') s.bench.push(player); else s.lines[moving.line][moving.index] = player;
      flash(`${player.name} es ${POS_WORD[player.position_id]}, no puede jugar de ${LINE_WORD[line][0]}.`);
      return;
    }
    s.lines[line][index] = player;
    if (target) {
      if (moving.from === 'bench') s.bench.push(target); else s.lines[moving.line][moving.index] = target;
    }
    st.dirty = true; redraw();
  };
  const dropOnBench = (moving) => {
    if (moving.from === 'bench') return;
    const player = takeFrom(moving);
    if (player) s.bench.push(player);
    st.dirty = true; redraw();
  };
  const place = (target) => {
    if (!st.lifted) return false;
    const moving = st.lifted;
    st.lifted = null; st.status = ''; marking(null);
    if (target.bench) dropOnBench(moving); else dropOnSlot(moving, target.line, target.index);
    redraw();
    return true;
  };
  const applyFormation = (text) => {
    const [d, m, k] = text.split(',').map(Number);
    const want = {goalkeeper: 1, defender: d, midfield: m, striker: k};
    const spare = [];
    LINE_ORDER.forEach((line) => {
      const arr = s.lines[line] || [];
      while (arr.length > want[line]) { const p = arr.pop(); if (p) spare.push(p); }
      while (arr.length < want[line]) arr.push(null);
      s.lines[line] = arr;
    });
    // Fill the holes with reserves of that position, the rest to the bench.
    LINE_ORDER.forEach((line) => {
      s.lines[line] = s.lines[line].map((slot) => {
        if (slot) return slot;
        const pool = spare.concat(s.bench);
        const i = pool.findIndex((p) => p && p.position_id === LINE_POS[line]);
        if (i < 0) return null;
        const chosen = pool[i];
        const inSpare = spare.indexOf(chosen);
        if (inSpare >= 0) spare.splice(inSpare, 1); else s.bench.splice(s.bench.indexOf(chosen), 1);
        return chosen;
      });
    });
    s.bench = s.bench.concat(spare);
    s.formation = [d, m, k];
    st.dirty = true; redraw();
  };
  const applyBest = () => {
    const best = s.best;
    if (!best) return;
    const everyone = [...LINE_ORDER.flatMap((l) => (s.lines[l] || []).filter(Boolean)), ...(s.bench || [])];
    const byId = Object.fromEntries(everyone.map((p) => [String(p.id), p]));
    const used = new Set();
    const lines = {};
    LINE_ORDER.forEach((l) => {
      lines[l] = (best.lines[l] || []).map((id) => { used.add(String(id)); return byId[String(id)] || null; });
    });
    s.lines = lines;
    s.bench = everyone.filter((p) => !used.has(String(p.id)));
    s.formation = best.formation;
    st.dirty = true;
    (panel().usage || {click() {}}).click('alineacion', 'poner el mejor once');
    redraw();
  };
  const save = async () => {
    if (LINE_ORDER.some((l) => (s.lines[l] || []).some((p) => !p))) {
      flash('Hay huecos sin cubrir: completa el once antes de guardar.');
      return;
    }
    const ids = (l) => s.lines[l].map((p) => p.player_team_id);
    st.saving = true; redraw();
    try {
      const data = await postJSON('/api/lineup', {goalkeeper: ids('goalkeeper')[0], defender: ids('defender'),
        midfield: ids('midfield'), striker: ids('striker'), formation: s.formation});
      st.dirty = false;
      s.formation = data.formation || s.formation;
      st.status = 'guardada ' + new Date().toLocaleTimeString('es-ES');
    } catch (err) { flash('No se ha guardado: ' + err.message); }
    finally { st.saving = false; redraw(); }
  };

  // What drags: who and from where.
  const source = (p, from, line, index) => ({id: String(p.id), pos: p.position_id, from, line, index});
  const draggable = (p, from, line, index) => ({
    draggable: true,
    onDragStart: (e) => {
      st.dragged = source(p, from, line, index);
      st.lastDrag = Date.now();
      clearInterval(st.watch);
      st.watch = setInterval(() => { if (quiet(DRAG_GIVE_UP)) endDrag(); }, 1000);
      e.currentTarget.classList.add('dragging');
      marking(st.dragged);
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', String(p.id));
    },
    onDragEnd: () => {
      endDrag();
      st.justDragged = true; setTimeout(() => { st.justDragged = false; }, 250);
    },
    // Dragging and clicking start the same way, so a drop must not open the card.
    onClick: (e) => {
      if (e.target.closest('.slot-grip')) return;
      if (place(from === 'bench' ? {bench: true} : {line, index})) return;
      if (st.justDragged) return;
      endDrag();
      panel().openDetail(p.id);
    },
  });
  const target = (where) => ({
    // Not preventing the default is what tells the browser "not here": it shows the no-drop cursor.
    onDragOver: (e) => {
      if (!st.dragged || !fits(st.dragged, where)) return;
      e.preventDefault(); e.dataTransfer.dropEffect = 'move';
      e.currentTarget.classList.add('drop-target');
    },
    // Moving over the face or the name inside fires a leave too; only leaving the box counts.
    onDragLeave: (e) => { if (!e.currentTarget.contains(e.relatedTarget)) e.currentTarget.classList.remove('drop-target'); },
    onDrop: (e) => {
      e.preventDefault(); e.currentTarget.classList.remove('drop-target');
      if (!st.dragged) return;
      const moving = st.dragged;
      endDrag();
      if (where.bench) dropOnBench(moving); else dropOnSlot(moving, where.line, where.index);
    },
  });
  // Without a mouse the grip lifts a player and the next tap drops him.
  const grip = (p, from, line, index) => html`<button class="slot-grip" type="button" title="Mover"
    onClick=${(e) => {
      e.stopPropagation();
      if (st.lifted && st.lifted.id === String(p.id)) { st.lifted = null; st.status = ''; }
      else { st.lifted = source(p, from, line, index); st.status = 'Toca el hueco donde va'; }
      marking(st.lifted);
      redraw();
    }}>⇅</button>`;
  const livePoints = (p) => {
    const m = s.live && s.live.players ? s.live.players[p.id] : null;
    return m && m.points != null ? m : null;
  };
  const liftedHere = (p) => st.lifted && st.lifted.id === String(p.id) ? ' lifted' : '';

  const shirt = (p, line, index) => {
    if (!p) return html`<div class="slot empty gap" data-line=${line} data-index=${index} title="No tienes con quien cubrir esta plaza"
      ...${target({line, index})} onClick=${() => place({line, index})}>⚠<br/>${LINE_LABEL[line]}<br/>sin cubrir</div>`;
    return html`<div class=${'slot tokslot' + liftedHere(p)} data-line=${line} data-index=${index} data-player=${p.id}
      data-pt=${p.player_team_id} title=${p.name + (p.next_rival ? ' · vs ' + p.next_rival + (p.next_home ? ' (en casa)' : ' (fuera)') : '')}
      ...${draggable(p, 'pitch', line, index)} ...${target({line, index})}>
      ${grip(p, 'pitch', line, index)}${p.listed_for ? html`<span class="tok-flag" title=${'en venta por ' + mny(p.listed_for)}><svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2.2 8.6V3.2a1 1 0 0 1 1-1h5.4l5.2 5.2a1 1 0 0 1 0 1.4l-4.4 4.4a1 1 0 0 1-1.4 0z"/><circle cx="5.4" cy="5.4" r="1.2"/></svg></span>` : null}
      <${ApiFace} p=${p} size="md"/>
      <span class="tok-name">${p.name}<${ShieldMark} p=${asShield(p)}/></span>
      <span class="tok-nums">${livePoints(p) ? html`<${LivePts} m=${livePoints(p)}/>` : html`<span class=${'tok-x ' + xClass(p.xpts || 0)}>${dec(p.xpts || 0)}</span><${Starts} p=${p}/>`}</span>
    </div>`;
  };
  const benchItem = (p) => {
    const pos = {1: 'POR', 2: 'DEF', 3: 'MED', 4: 'DEL'}[p.position_id] || 'ENT';
    return html`<div class=${'bench-item' + liftedHere(p)} data-player=${p.id} data-pt=${p.player_team_id} data-from="bench" title=${p.name}
      ...${draggable(p, 'bench')}>
      ${grip(p, 'bench')}<${ApiFace} p=${p} size="sm"/>
      <span class="bench-who"><span class="bench-name">${p.name}<${ShieldMark} p=${asShield(p)}/></span>
        <span class="bench-sell">${sellState(p)}</span></span>
      <${Starts} p=${p}/>
      <span class=${'pos pos-' + pos.toLowerCase()}>${pos}</span>
      <span class=${'tx ' + xClass(p.xpts || 0)}>${dec(p.xpts || 0)}</span>
    </div>`;
  };

  const all = [...(s.formations.free || []), ...(s.formations.premium || [])];
  const current = (s.formation || []).join(',');
  const savedXPts = LINE_ORDER.reduce((sum, l) => sum + (s.lines[l] || []).reduce((t, p) => t + (p ? (p.xpts || 0) : 0), 0), 0);
  const status = st.status || (st.dirty ? 'cambios sin guardar' : (s.writes_enabled ? '' : 'servidor en solo lectura'));
  return html`<${Frame} st=${st} formation=${(s.formation || []).join('-')}
      best=${s.best && s.best.xpts - savedXPts >= 0.05 ? html`Tu mejor once suma <b>${dec(s.best.xpts)}</b>; el que tienes, <b>${dec(savedXPts)}</b>. <button type="button" class="pitch-apply" onClick=${applyBest}>Poner el mejor</button>` : null}
      select=${html`<select id="pitch-formation-select" value=${current} onChange=${(e) => applyFormation(e.currentTarget.value)}>${all.map((f) => {
        const premium = (s.formations.premium || []).includes(f);
        return html`<option value=${f}>${f.replace(/,/g, '-')}${premium ? ' (premium)' : ''}</option>`;
      })}</select>`}
      status=${status} onReset=${load} onSave=${save} canSave=${st.dirty && s.writes_enabled && !st.saving} saving=${st.saving}
      alert=${alert(s, applyFormation)}>
    ${s.live ? html`<div class="week-live"><span class="ldot"></span>J${s.live.week} <b>${dec(s.live.points, 0)} pts</b></div>` : null}
    <div class="pitch" id="pitch">${LINE_ORDER.map((line) => html`<div class="pitch-line" data-line=${line}>${(s.lines[line] || []).map((p, i) => shirt(p, line, i))}</div>`)}</div>
    <aside class="bench" id="bench" ...${target({bench: true})} onClick=${() => place({bench: true})}>
      <h3>Banquillo</h3>
      <div class="bench-list" id="bench-list">${(s.bench || []).length ? s.bench.map(benchItem) : html`<p class="bench-empty">Sin reservas</p>`}</div>
    </aside>
  <//>`;
}

// A hole in the eleven is points not played, so it is said at the top with the way out beside
// it: the formation that fits the players who can play, if any. Eleven shirts with a suspended
// player among them are ten players and one named hole.
function alert(s, applyFormation) {
  const holes = []; let missing = 0; const idle = [], doubts = [];
  LINE_ORDER.forEach((line) => {
    const slots = s.lines[line] || [];
    slots.forEach((p) => { if (cannotPlay(p)) idle.push(p); else if (p && health(p)) doubts.push(p); });
    const empty = slots.filter((p) => !p).length;
    if (!empty) return;
    missing += empty;
    holes.push(`${empty} ${LINE_WORD[line][empty > 1 ? 1 : 0]}`);
  });
  const doubtLine = doubts.length ? html`<span class="pitch-doubt">${doubts.map((p, i) => html`${i ? ' · ' : ''}<b>${p.name}</b>: ${health(p).label.toLowerCase()}${p.start_probability != null ? ` (${p.start_probability} %)` : ''}`)}</span>` : null;
  if (!missing && !idle.length) return doubtLine ? {soft: true, body: doubtLine} : null;
  const have = {1: 0, 2: 0, 3: 0, 4: 0}, can = {1: 0, 2: 0, 3: 0, 4: 0};
  const tally = (p) => { if (!p) return; have[p.position_id]++; if (!cannotPlay(p)) can[p.position_id]++; };
  LINE_ORDER.forEach((line) => (s.lines[line] || []).forEach(tally));
  (s.bench || []).forEach(tally);
  const squad = have[1] + have[2] + have[3] + have[4];
  const playable = can[1] + can[2] + can[3] + can[4];
  const fits = (f) => { const [d, m, k] = f.split(',').map(Number); return can[1] >= 1 && can[2] >= d && can[3] >= m && can[4] >= k; };
  const free = (s.formations.free || []).find(fits);
  const premium = free ? null : (s.formations.premium || []).find(fits);
  const option = free || premium;
  const shape = (s.formation || []).join('-');
  const parts = [];
  if (missing) parts.push(html`<span>⚠ <b>Once incompleto</b>: el ${shape} pide 11 y sales con ${11 - missing}. Falta${missing > 1 ? 'n' : ''} ${holes.join(' y ')}.</span>`);
  if (idle.length) {
    parts.push(html`<span>⚠ ${idle.map((p, i) => html`${i ? ', ' : ''}<b>${p.name}</b>${health(p) ? ` (${health(p).label.toLowerCase()})` : ''}`)} en el campo sin poder jugar: esa plaza no puntua.</span>`);
  }
  if (option) {
    parts.push(html`<span>Con <b>${option.replace(/,/g, '-')}</b>${premium ? ' (premium)' : ''} cuadras el once sin contar a quien no puede jugar.</span>`,
      html`<button type="button" onClick=${() => applyFormation(option)}>Cambiar a ${option.replace(/,/g, '-')}</button>`);
  } else if (playable < 11) {
    parts.push(html`<span>Hoy solo pueden jugar ${playable} de tus ${squad}: ninguna formacion cuadra el once, y cambiarla no lo arregla. Toca fichar.</span>`);
  } else {
    parts.push(html`<span>Ninguna formacion cuadra con ${squad} jugadores: toca fichar.</span>`);
  }
  return {soft: false, body: html`${parts}${doubtLine}`};
}

// The section's frame, the same markup the page used to carry as a static piece.
function Frame({st, formation = '', best, select, status, onReset, onSave, canSave, saving, alert, children}) {
  return html`<div class="block"><div class="sec-head"><h2>Alineación<span class="count" id="pitch-formation">${formation}</span></h2>
      <p><span class="on-mouse">arrastra entre el campo y el banquillo</span><span class="on-touch">levanta con ⇅ y toca el hueco</span></p></div>
    <p class="pitch-best" id="pitch-best" hidden=${!best}>${best}</p>
    <div class="pitch-bar">
      <label>Formación ${select || html`<select id="pitch-formation-select"></select>`}</label>
      <span id="pitch-status" class="kpi-label" style=${st.warn ? 'color:var(--warning)' : undefined}>${status || ''}</span>
      ${st.dirty ? html`<button id="pitch-reset" type="button" onClick=${onReset}>Descartar cambios</button>` : null}
      <button id="pitch-save" class="primary" type="button" disabled=${!canSave} onClick=${onSave}>${saving ? 'Guardando…' : 'Guardar alineación'}</button>
    </div>
    <p class=${'pitch-alert' + (alert && alert.soft ? ' soft' : '')} id="pitch-alert" hidden=${!alert}>${alert ? alert.body : null}</p>
    <div class="pitch-wrap">${children}</div></div>`;
}

export {Lineup};
