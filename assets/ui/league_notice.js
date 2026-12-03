import {esMoney} from './format.js';
import {flash} from './dialogs.js';

// A new line in the league log, worded the way the app's own notification would.
function moveLine(m) {
  const who = m.actor || '';
  switch (m.type_id) {
    case 1: return m.seller ? `${m.player} pasa de ${m.seller} a ${m.buyer}` : `${m.buyer} ficha a ${m.player}`;
    case 31: return `${m.buyer || who} ficha a ${m.player} del mercado`;
    case 33: return `${m.seller || who} vende a ${m.player} al mercado`;
    case 6: return `${m.buyer || who} cobra el premio de la jornada`;
    case 9: return `${who} entra en la liga`;
    case 4: return `${who} blinda a ${m.player}`;
    default: return m.player ? `${who}: ${m.kind}, ${m.player}` : `${who}: ${m.kind}`;
  }
}

export function showLeague(message) {
  const lines = (message.moves || []).map((m) => ({text: moveLine(m), tag: m.clausulazo ? 'clausulazo' : '',
    amount: m.amount ? esMoney(m.amount) : ''}));
  if (message.more) lines.push({text: `y ${message.more} movimientos más`});
  const rows = (message.cash || []).map((c) => ({label: 'Caja de ' + c.manager, before: esMoney(c.before),
    after: esMoney(c.after), delta: (c.delta > 0 ? '+' : '') + esMoney(c.delta), sign: c.delta > 0 ? 'up' : 'down'}));
  if (lines.length || rows.length) flash('Movimientos en la liga', null, rows.length ? rows : null, lines.length ? lines : null);
}
