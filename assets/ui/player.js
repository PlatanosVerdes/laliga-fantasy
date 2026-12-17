import {html, useState, useEffect, panel} from './lib.js';
import {Face, Tags, Role, Crest, Countdown, Button, ShieldMark, Switch, Icon} from './components.js';
import {dec, mny, fmt, signed, exact, group, digits, whenShort, since, health} from './format.js';
import {getJSON, postJSON, useStamp} from './api.js';
import {runAction, toggleAlways, toggleAutoShield} from './actions.js';
import {StarAct, CompareButton} from './view.js';

const weekClass = (w) => {
  const p = w.points;
  return p == null ? (w.forecast != null ? 'fc' : 'na') : p < 0 ? 'rd' : p >= 8 ? 'g' : p >= 4 ? 'bl' : 'br';
};

// One strip, scrolled to the latest matchday: the earlier ones are a swipe to the left.
const toLatest = (strip) => { if (strip) strip.scrollLeft = strip.scrollWidth; };

function Weeks({weeks}) {
  if (!weeks || !weeks.length) return null;
  const legend = weeks.some((w) => w.forecast != null) ? ' · en pequeño, lo previsto' : '';
  return html`<div class="pc-h">Puntos por jornada<span class="pc-h-note">${legend}</span></div>
    <div class="pc-wks" ref=${toLatest}>${weeks.map((w) => {
      const p = w.points;
      const shown = p == null ? (w.forecast != null ? dec(w.forecast) : '–') : p;
      const tip = `Jornada ${w.week}${w.rival ? ' · ' + w.rival : ''}${w.ideal ? ' · once ideal' : ''}` +
        (w.forecast != null ? ' · previsto ' + dec(w.forecast) : '');
      return html`<span class=${'pc-wk' + (w.ideal ? ' ideal' : '')} data-tip=${tip}>
        <b class=${weekClass(w)}>${shown}</b>${p != null && w.forecast != null ? html`<small>${dec(w.forecast)}</small>` : null}<i>J${w.week}</i></span>`;
    })}</div>`;
}

// The ranges the value curve can be cut to, the last one kept between sheets.
const RANGES = [['7', '7 d'], ['30', '30 d'], ['all', 'todo']];
const RANGE_KEY = 'fantasy-value-range';
const savedRange = () => { try { return localStorage.getItem(RANGE_KEY) || 'all'; } catch (e) { return 'all'; } };

// A curve that says, under the cursor, how much and on what day.
function ValueChart({history}) {
  const known = (history || []).filter((h) => h.value != null);
  const [hover, setHover] = useState(null);
  const [range, setRange] = useState(savedRange);
  const pick = (next) => {
    setRange(next); setHover(null);
    try { localStorage.setItem(RANGE_KEY, next); } catch (e) { /* a preference only */ }
  };
  const days = range === 'all' ? known : known.slice(-Number(range));
  if (days.length < 3) return null;
  const values = days.map((d) => d.value);
  const w = 440, h = 90, lo = Math.min(...values), hi = Math.max(...values), span = (hi - lo) || 1;
  const step = w / (values.length - 1);
  const y = (v) => h - 4 - (v - lo) / span * (h - 12);
  const path = values.map((v, i) => `${(i * step).toFixed(1)},${y(v).toFixed(1)}`).join(' ');
  const tone = values[values.length - 1] >= values[0] ? 'var(--pole-pos)' : 'var(--pole-neg)';
  const move = (event) => {
    const point = event.touches ? event.touches[0] : event;
    if (!point) return;
    const box = event.currentTarget.getBoundingClientRect();
    const ratio = Math.min(1, Math.max(0, (point.clientX - box.left) / box.width));
    setHover({index: Math.round(ratio * (values.length - 1)), ratio, width: box.width});
  };
  const at = hover && days[hover.index];
  const change = at && values[0] ? (at.value - values[0]) / values[0] * 100 : 0;
  return html`<div class="chart-head"><div class="pc-h">Valor · ${days.length} días</div>
      ${known.length > 7 ? html`<div class="range-pick" role="group" aria-label="Rango">${RANGES.map(([id, label]) => html`<button type="button"
        class=${range === id ? 'on' : undefined} aria-pressed=${range === id ? 'true' : 'false'} onClick=${() => pick(id)}>${label}</button>`)}</div>` : null}</div>
    <div class="chart-wrap">
      <svg class="drawer-chart" width="100%" height=${h} viewBox=${`0 0 ${w} ${h}`} preserveAspectRatio="none"
          aria-label="Historico de valor" onMouseMove=${move} onTouchMove=${move} onMouseLeave=${() => setHover(null)}>
        <polyline points=${path} fill="none" stroke=${tone} stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
        ${at ? html`<line x1=${hover.index * step} y1="0" x2=${hover.index * step} y2=${h} stroke="var(--muted)" stroke-width="1" stroke-dasharray="3 3" style="opacity:.6"/>
          <circle cx=${hover.index * step} cy=${y(at.value)} r="3.5" fill=${tone}/>` : null}
      </svg>
      ${at ? html`<div class="chart-tip" style=${'left:' + Math.min(hover.width - 120, Math.max(0, hover.ratio * hover.width - 60)) + 'px'}>
        <b>${exact(at.value)}</b><span>${at.date || ''}</span>
        <span class=${change >= 0 ? 'up' : 'down'}>${change >= 0 ? '+' : ''}${change.toFixed(1)}% desde el inicio</span></div>` : null}
    </div>
    <p class="drawer-note">Valor diario, últimos ${days.length} días · mín ${fmt(lo)} · máx ${fmt(hi)} · pasa el cursor para ver cada día</p>`;
}

function lastWeekPct(history) {
  const days = (history || []).filter((h) => h.value != null);
  if (days.length < 8) return null;
  const now = days[days.length - 1].value, then = days[days.length - 8].value;
  return then ? (now / then - 1) * 100 : null;
}

// Tiles by meaning, one row each: performance, money, availability, the season. A tile with
// nothing to say is left out rather than drawn empty.
function Tiles({data}) {
  const p = data.player, l = data.listing || {}, facts = data.facts || {};
  const tile = (k, v, sm, cls, href) => ({k, v, sm, cls, href});
  const past = lastWeekPct(data.history), projected = p.projected_pct;
  const trend = past != null ? past : projected;
  const starts = p.start_probability, xp = p.xpts || 0;
  const xpTile = tile('xPts / jornada', dec(p.xpts), p.rank ? `score #${p.rank}` : '',
    xp >= 6 ? 't-good' : xp >= 3.5 ? 't-info' : xp >= 2 ? 't-warn' : 't-bad');
  const startsTile = starts != null ? tile('Titular', starts + ' %',
    p.role ? html`<${Role} role=${p.role} link/>` : p.hierarchy ? p.hierarchy
      : (p.start_probability_source === 'ficha' ? `J${p.start_week || ''} en su ficha` : ''),
    starts >= 75 ? 't-good' : starts >= 50 ? 't-warn' : 't-bad') : null;
  const nextTile = p.next_rival ? tile('Próximo', html`<${Crest} id=${p.next_rival_id}/>${p.next_rival}`, p.next_home ? 'en casa' : 'fuera') : null;
  const valueTile = tile('Valor', mny(p.value), l.market_id ? `en venta por ${mny(l.min_bid)}` : '');
  const ceilingTile = tile('Techo rentable', p.ideal_bid ? mny(p.ideal_bid) : p.detail_pending ? 'sin leer' : 'sin margen',
    (p.ff_url ? '↗ futbolfantasy' : (p.ideal_bid ? 'futbolfantasy' : '')) + (p.detail_age ? ` · ${p.detail_age}` : ''), 't-ceiling', p.ff_url);
  const clauseTile = p.clause ? tile('Cláusula', mny(p.clause), p.value ? `${dec(p.clause / p.value, 2)}x su valor` : '') : null;
  let payableTile = null;
  if (p.clause) {
    const shut = facts.window_open === false || (facts.closes && new Date(facts.closes) <= new Date());
    if (p.shielded && p.shielded_until) payableTile = tile('Clausulable', `blindado hasta ${whenShort(p.shielded_until)}`, '', 't-info');
    else if (p.clause_locked && p.clause_locked_until) payableTile = tile('Clausulable',
      html`se libera en <${Countdown} until=${p.clause_locked_until}/>`, whenShort(p.clause_locked_until), 't-warn');
    else if (shut && facts.opens) payableTile = tile('Clausulable', `se abre ${whenShort(facts.opens)}`, 'ventana de cláusulas cerrada', 't-warn');
    else payableTile = tile('Clausulable', 'pagable ya', '', 't-good');
  }
  const bidsTile = (l.kind === 'libre' || l.expires) ? tile('Pujas', l.bids || 'ninguna',
    l.expires ? 'cierra ' + String(l.expires).slice(11, 16) : '') : null;
  let sellTile = null;
  if (p.is_mine) {
    const rule = facts.hold_except ? 'excepción: ' + facts.hold_except : undefined;
    sellTile = p.sale_locked && p.hold_until
      ? tile('Puedes venderlo', html`<span data-tip=${rule}>🔒 en <${Countdown} until=${p.hold_until}/></span>`, 'norma de la liga', 't-warn')
      : tile('Puedes venderlo', html`<span data-tip=${rule}>ya</span>`, '', 't-good');
  }
  const boughtTile = p.bought_at ? tile('Fichado', since(p.bought_at), '') : null;
  const seasonTile = p.season_points != null ? tile('Puntos temporada', p.season_points,
    p.last_season_points ? `25/26: ${p.last_season_points}` : '') : null;
  const trendTile = trend != null ? tile('Valor 7d', `${signed(trend)} %`,
    past != null && projected != null ? `prevé ${signed(projected)} % en 7 días` : (past == null ? 'previsión' : ''),
    trend >= 0 ? 't-good' : 't-bad') : null;
  const rows = [
    [xpTile, startsTile, nextTile],
    [valueTile, ceilingTile, clauseTile],
    [payableTile, bidsTile, sellTile || boughtTile],
    [seasonTile, trendTile, sellTile ? boughtTile : null],
  ].map((row) => row.filter(Boolean)).filter((row) => row.length);
  const draw = (t) => {
    const inner = html`<span>${t.k}</span><b>${t.v}</b>${t.sm ? html`<small>${t.sm}</small>` : null}`;
    return t.href
      ? html`<a class=${(t.cls || '') + ' t-link'} href=${t.href} target="_blank" rel="noopener" data-tip="Su ficha en futbolfantasy">${inner}</a>`
      : html`<div class=${t.cls || ''}>${inner}</div>`;
  };
  return html`<div class="pc-tiles">${rows.map((row) => html`<div class="pc-grid">${row.map(draw)}</div>`)}</div>`;
}

const isDanger = (a) => !!a.danger || a.op === 'decline_offer' || a.op === 'withdraw';

function Note({a, extra}) {
  return html`<p class="pc-info">${a.label}${a.deadline ? html`, quedan <${Countdown} until=${a.deadline}/>` : null}${extra}</p>`;
}

// The standing listing: one switch arms or drops the rule; while it is on, the price beside it
// opens the one line of settings: the price, saved on Enter or on leaving the field, and the
// automatic sale, saved as it is switched. Same /api/always payloads as the old Guardar.
function AlwaysBlock({a, player, lead}) {
  const floor = a.good_floor || 0;
  const [on, setOn] = useState(!!a.on);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState({min: a.min_price ? group(a.min_price) : '',
    auto: !!a.auto_sell || !!a.accept_above, accept: a.accept_above || 0});
  const [min, setMin] = useState(saved.min);
  const [open, setOpen] = useState(false);
  const flip = async () => {
    setBusy(true);
    setOn(!on);
    try {
      const now = await toggleAlways(player);
      setOn(now);
      setOpen(now);
    } catch (e) { setOn(on); setError('No he podido cambiarlo: ' + e.message); }
    finally { setBusy(false); }
  };
  const amounts = (minText, accept) => postJSON('/api/always', {id: player.id, name: player.name,
    min_price: digits(minText) || 0, accept_above: accept});
  const savePrice = async () => {
    if (min === saved.min) { setOpen(false); return; }
    setError('');
    try {
      const data = await amounts(min, saved.accept);
      const next = data.min_price ? group(data.min_price) : '';
      setMin(next);
      setSaved({...saved, min: next});
      setOpen(false);
    } catch (e) { setError('No se ha guardado: ' + e.message); }
  };
  const flipAuto = async () => {
    const auto = !saved.auto;
    setError('');
    setSaved({...saved, auto});
    try {
      await postJSON('/api/always', {id: player.id, name: player.name, auto_sell: auto});
      // A pinned amount sells on its own whatever the switch says, so switching off clears it.
      if (!auto && saved.accept) await amounts(saved.min, 0);
      setSaved({...saved, auto, accept: auto ? saved.accept : 0});
    } catch (e) { setSaved(saved); setError('No se ha guardado: ' + e.message); }
  };
  const typed = (event) => {
    const n = digits(event.currentTarget.value);
    setMin(isNaN(n) ? '' : group(n));
  };
  const floorTip = 'Se vende sola si llega una oferta buena: la mayor de lo que pides, su valor ×1,02 y ' +
    'el techo rentable de futbolfantasy. Ahora: ' + (floor ? exact(saved.accept || floor) + ' (' + a.good_source + ')' : 'sin dato') + '.' +
    (a.room <= 0 ? ' Es tu último jugador de esa posición: no lo venderé solo.' : '');
  // Escape folds the settings before it reaches the card, which would close on it.
  useEffect(() => {
    if (!open) return undefined;
    const fold = (e) => { if (e.key === 'Escape') { e.stopPropagation(); setMin(saved.min); setOpen(false); } };
    document.addEventListener('keydown', fold, true);
    return () => document.removeEventListener('keydown', fold, true);
  }, [open, saved.min]);
  const price = digits(saved.min) || a.value || 0;
  const label = (price ? (price / 1e6).toFixed(1) + 'M' : '') + (saved.auto ? ' · vende solo' : '');
  return html`<div class="aw-line">${lead && lead.length ? html`<div class="drawer-actions pc-acts aw-lead">${lead}</div>` : null}
    <div class="aw">
      <div class="aw-row">
        <span class="aw-label">Siempre en mercado <i class="aw-i" data-tip="Lo vuelve a poner en venta cada vez que caduca su anuncio, al precio que digas.">ⓘ</i></span>
        <span class="aw-end">${on ? html`<span class="aw-sum">${label}</span>` : null}
          <${Switch} on=${on} disabled=${busy} label="Siempre en mercado" onChange=${flip}/>
          ${on ? html`<button type="button" class="aw-gear" aria-expanded=${open} aria-label="Ajustes" title="Ajustes"
            onMouseDown=${(e) => e.preventDefault()} onClick=${() => (open ? savePrice() : setOpen(true))}><${Icon} name="gear"/></button>`
            : html`<span class="aw-gear" aria-hidden="true"></span>`}</span>
      </div>
    </div>
    ${on && open ? html`<div class="aw aw-sub">
      <label class="aw-price">se vuelve a anunciar a
        <input type="text" inputmode="numeric" autocomplete="off" value=${min}
          placeholder=${a.value ? group(a.value) : 'valor de mercado'} onInput=${typed} onBlur=${savePrice}
          onKeyDown=${(e) => { if (e.key === 'Enter') { e.preventDefault(); e.currentTarget.blur(); } }}/></label>
      <span class="aw-auto"><span data-tip=${floorTip}>Venta automática</span>
        <${Switch} on=${saved.auto} label="Venta automática" onChange=${flipAuto}/></span>
    </div>` : null}</div>
    ${error ? html`<p class="bid-error">${error}</p>` : null}`;
}

// Autoblindaje: one switch, and below it what the plan is waiting for while it is on.
function AutoShieldBlock({a, player}) {
  const [on, setOn] = useState(!!a.on);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const flip = async () => {
    const next = !on;
    setBusy(true);
    setOn(next);
    setError('');
    try { setOn(await toggleAutoShield(player, next)); } catch (e) { setOn(!next); setError('No he podido cambiarlo: ' + e.message); }
    finally { setBusy(false); }
  };
  const tip = 'Lo blindo solo cuando su cláusula se puede pagar y algún rival tiene con qué, ' +
    'sin quitar sitio a los blindajes que programes tú.';
  return html`<div class="aw aw-shield">
      <div class="aw-row">
        <span class="aw-label">Autoblindaje <i class="aw-i" data-tip=${tip}>ⓘ</i></span>
        <span class="aw-end"><${Switch} on=${on} disabled=${busy} label="Autoblindaje" onChange=${flip}/></span>
      </div>
      ${on && a.status ? html`<p class="aw-note">${a.status}</p>` : null}
    </div>
    ${error ? html`<p class="bid-error">${error}</p>` : null}`;
}

const FICHAR_ORDER = ['bid', 'modify_bid', 'cancel_bid', 'buy_offer', 'change_offer', 'cancel_offer', 'direct_offer', 'raid', 'pay_clause'];
const GROUPS = [['oferta', 'Oferta'], ['mercado', 'Mercado'], ['clausula', 'Cláusula'], ['fichar', 'Fichar']];

function offerWho(a) {
  return a.from_market || a.from === 'el mercado' ? 'del mercado' : 'de ' + a.from;
}

// The actions by topic, each with its small label. One button only is filled: the one the
// server marked as the panel's recommendation for him.
function Actions({data, reopen}) {
  const p = data.player;
  const actions = data.actions || [];
  if (!actions.length) return null;
  const run = (a) => runAction(a, p, {fromCard: true, reopen});
  const button = (a, label) => {
    const tone = a.primary ? 'primary' : isDanger(a) && !/^(accept|decline)_offer$/.test(a.op) ? 'danger' : 'outline';
    const tip = a.primary && a.why ? 'recomendado: ' + a.why : a.note;
    return html`<${Button} place="card" tone=${tone} on=${a.op === 'raid' && a.on} disabled=${!!a.blocked}
      tip=${tip} onClick=${() => run(a)}>${label || a.label}${a.blocked ? ' — no te llega' : ''}<//>`;
  };
  const sections = [];
  for (const [key, title] of GROUPS) {
    const mine = actions.filter((a) => a.group === key);
    if (!mine.length) continue;
    if (key === 'oferta') {
      for (const accept of mine.filter((a) => a.op === 'accept_offer')) {
        const decline = mine.find((a) => a.op === 'decline_offer' && a.offer_id === accept.offer_id);
        sections.push(html`<div class="pc-group">
          <div class="pc-gl">${title} ${offerWho(accept)}</div>
          <div class="pc-gb drawer-actions pc-acts">${button(accept, 'Aceptar ' + mny(accept.amount))}${decline ? button(decline, 'Rechazar') : null}</div>
          ${accept.why ? html`<p class="pc-info">${accept.why}</p>` : null}
          ${accept.expires ? html`<p class="pc-info">caduca en <${Countdown} until=${accept.expires}/>${accept.created ? ' · ofrecida ' + since(accept.created) : ''}</p>` : null}
        </div>`);
      }
      continue;
    }
    const order = (a) => FICHAR_ORDER.indexOf(a.op);
    const rest = mine.filter((a) => a.kind !== 'note' && !['always', 'cancel_shield', 'cancel_raise', 'auto_shield'].includes(a.op))
      .sort((one, two) => key === 'fichar' ? order(one) - order(two) : 0);
    const always = mine.find((a) => a.op === 'always');
    const autoShield = mine.find((a) => a.op === 'auto_shield');
    const cancels = mine.filter((a) => a.op === 'cancel_shield' || a.op === 'cancel_raise');
    const cancelFor = (note) => cancels.find((c) => note.deadline && c.at === note.deadline);
    const cancelLink = (c) => html` <button type="button" class="pc-link" onClick=${() => run(c)}>cancelar</button>`;
    sections.push(html`<div class="pc-group">
      <div class="pc-gl">${title}</div>
      ${rest.length && !always ? html`<div class="pc-gb drawer-actions pc-acts">${rest.map((a) => button(a))}</div>` : null}
      ${always ? html`<${AlwaysBlock} a=${always} player=${p} lead=${rest.map((a) => button(a))}/>` : null}
      ${autoShield ? html`<${AutoShieldBlock} a=${autoShield} player=${p}/>` : null}
      ${mine.filter((a) => a.kind === 'note').map((a) => html`<${Note} a=${a} extra=${cancelFor(a) ? cancelLink(cancelFor(a)) : null}/>`)}
      ${cancels.filter((c) => c.op === 'cancel_shield' && !mine.some((a) => a.kind === 'note' && a.deadline === c.at))
        .map((c) => html`<p class="pc-info">Blindaje programado ${whenShort(c.at)}${cancelLink(c)}</p>`)}
    </div>`);
  }
  return html`<div class="pc-h">Acciones</div><div class="pc-groups">${sections}</div>`;
}

// The last card of each player, drawn at once when it is opened again while the fresh one loads.
const seenCards = new Map();

export function PlayerPopup({id, from}) {
  const [state, setState] = useState(() => ({data: seenCards.get(String(id)) || null, error: null}));
  // Asked again whenever the world moves, a write of ours included: the card shows what is.
  const stamp = useStamp();
  useEffect(() => {
    let current = true;
    getJSON('/api/player/' + id).then((data) => {
      seenCards.set(String(id), data);
      if (current) setState({data, error: null});
    }, (error) => current && setState((before) => ({data: before.data, error: before.data ? null : error})));
    return () => { current = false; };
  }, [id, stamp]);
  if (state.error) return html`<p class="empty">Solo disponible en la version servida (<code>fantasy serve</code>).</p>`;
  const data = state.data;
  if (!data) return html`<p class="empty">Cargando…</p>`;
  const page = panel();
  const p = data.player, row = data.row || {};
  const owner = p.is_mine ? 'tuyo' : p.owner && p.owner_team_id
    ? html`<button class="p-name" type="button" onClick=${(e) => { e.stopPropagation(); page.openManager(p.owner_team_id); }}>${p.owner}</button>`
    : (p.owner || 'libre');
  const h = health(p), a = p.absence || {};
  const reopen = () => page.openDetail(p.id);
  return html`
    ${from ? html`<button class="drawer-back" type="button"
      onClick=${() => { page.usage.click('ficha', 'volver a la plantilla'); page.openManager(from.id); }}>← ${from.label}</button>` : null}
    <div class="pc-head"><${Face} p=${row} size="xl"/><div class="pc-who"><h3>${p.name}<${ShieldMark} p=${row}/>
      <${StarAct} a=${{args: {id: String(p.id), name: p.name, on: p.starred}}}/></h3>
      <div class="pc-sub"><span class=${'pos pos-' + (p.position || '').toLowerCase().slice(0, 3)}>${p.position}</span>
        <span class="tags"><${Tags} p=${row} owner=${owner} roleLink
          lock=${p.hold_until ? whenShort(p.hold_until) : ''} alerts=${false}/></span>
        <${CompareButton} id=${p.id} name=${p.name} pos=${p.position}/></div></div></div>
    ${h ? html`<div class=${'pc-status ' + h.ring}>${h.glyph === 'card' ? '' : '✚ '}${[h.label, a.reason, a.since, a.until].filter(Boolean).join(' · ')}</div>` : null}
    <${Tiles} data=${data}/>
    ${p.ff_range ? html`<p class="drawer-note ff-range" data-tip="Su temporada según futbolfantasy">${p.ff_range}</p>` : null}
    <${Weeks} weeks=${data.weeks}/>
    <${ValueChart} history=${data.history}/>
    <${Actions} data=${data} reopen=${reopen}/>
    ${data.writes_enabled ? null : html`<p class="drawer-note">Servidor en modo solo lectura: las operaciones estan desactivadas.</p>`}`;
}
