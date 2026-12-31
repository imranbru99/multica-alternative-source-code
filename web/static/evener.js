(() => {
  const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const busy = () => { const a = document.activeElement; return a && /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName); };
  const dirty = () => $$('main textarea, main input:not([type=hidden]):not([type=checkbox]):not([type=radio]):not([type=search])').some(f => f.value !== f.defaultValue);
  const toast = t => { const d = document.createElement('div'); d.className = 'toast'; d.setAttribute('role', 'status'); d.textContent = t; document.body.append(d); setTimeout(() => d.remove(), 7000); };

  // The part of the page that others change is fetched again. A form that somebody is writing in stays.
  let wait = 0, dragging = false;
  const fresh = async () => {
    wait = 0;
    const box = $('[data-live]');
    if (!box) return;
    if (dragging || document.hidden || busy() || dirty() || $('details[open]', box)) { const n = $('#news'); if (n) n.hidden = false; return; }
    const r = await fetch(location.href, { headers: { Accept: 'text/html' } }).catch(() => null);
    if (!r || !r.ok || dragging || busy()) return;
    const doc = new DOMParser().parseFromString(await r.text(), 'text/html'), now = $('[data-live]', doc);
    if (!now) return;
    const lanes = $('.lanes', box), x = lanes ? lanes.scrollLeft : 0;
    box.replaceWith(document.importNode(now, true));
    if (x) $('.lanes').scrollLeft = x;
    setup();
  };
  const soon = () => { if (!wait) wait = setTimeout(fresh, 900); };
  if (window.live) live.addEventListener('board', soon);
  document.addEventListener('visibilitychange', () => { if (!document.hidden && $('#news') && !$('#news').hidden) { $('#news').hidden = true; soon(); } });

  const move = async (key, state, after) => {
    const b = new URLSearchParams({ key, state, after });
    const r = await fetch('/app/drag', { method: 'POST', body: b }).catch(() => null);
    if (!r) toast('The server cannot be reached. Nothing has been moved.');
    else if (!r.ok) toast((await r.json().catch(() => ({}))).error || 'This card cannot be moved.');
    fresh();
  };
  function setup() {
    let held = null;
    $$('.kard[draggable=true]').forEach(k => {
      k.ondragstart = e => { held = k; dragging = true; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', k.dataset.key); k.classList.add('drag'); };
      k.ondragend = () => { dragging = false; k.classList.remove('drag'); $$('.over').forEach(o => o.classList.remove('over')); };
    });
    $$('.lane').forEach(l => {
      const spot = y => $$('.kard', l).find(c => c !== held && y < c.getBoundingClientRect().top + c.offsetHeight / 2);
      l.ondragover = e => { if (!held) return; e.preventDefault(); $$('.over').forEach(o => o.classList.remove('over')); (spot(e.clientY) || l).classList.add('over'); };
      l.ondrop = e => {
        if (!held) return;
        e.preventDefault();
        const next = spot(e.clientY), all = $$('.kard', l).filter(c => c !== held), at = next ? all.indexOf(next) : all.length;
        const k = held, after = at > 0 ? all[at - 1].dataset.key : '';
        held = null; dragging = false;
        move(k.dataset.key, l.dataset.state, after);
      };
    });
  }
  setup();

  // Keys
  const items = () => $$('.kard, tr[data-key]');
  let cur = -1;
  const show = () => { items().forEach((c, i) => c.classList.toggle('cur', i === cur)); const c = items()[cur]; if (c) c.scrollIntoView({ block: 'nearest', inline: 'nearest' }); };
  const help = () => {
    const old = $('.keys'); if (old) { old.remove(); return; }
    const d = document.createElement('div'); d.className = 'keys'; d.setAttribute('role', 'dialog'); d.setAttribute('aria-label', 'Keys');
    d.innerHTML = '<div><h2 style="margin-top:0">Keys</h2><dl><dt><kbd>n</kbd></dt><dd>write an issue</dd><dt><kbd>/</kbd></dt><dd>search</dd><dt><kbd>j</kbd> <kbd>k</kbd></dt><dd>next and previous issue</dd><dt><kbd>Enter</kbd></dt><dd>open it</dd><dt><kbd>[</kbd> <kbd>]</kbd></dt><dd>move the card to the column before or after</dd><dt><kbd>b</kbd></dt><dd>board</dd><dt><kbd>l</kbd></dt><dd>issues</dd><dt><kbd>i</kbd></dt><dd>inbox</dd><dt><kbd>?</kbd></dt><dd>this list</dd></dl></div>';
    d.onclick = () => d.remove(); document.body.append(d);
  };
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') { const k = $('.keys'); if (k) k.remove(); if (busy()) document.activeElement.blur(); return; }
    if (busy() || e.ctrlKey || e.metaKey || e.altKey || !document.body.classList.contains('app')) return;
    const c = items()[cur], go = { n: '/app/write', b: '/app/board', l: '/app/list', i: '/app/inbox' }[e.key];
    if (go) location.href = go;
    else if (e.key === '/') { const q = $('input[type=search]'); if (q) { q.focus(); q.select(); } else location.href = '/app/list'; }
    else if (e.key === 'j' || e.key === 'k') { cur = Math.max(0, Math.min(items().length - 1, cur + (e.key === 'j' ? 1 : -1))); show(); }
    else if (e.key === 'Enter' && c && document.activeElement === document.body) location.href = '/app/issue/' + c.dataset.key;
    else if ((e.key === '[' || e.key === ']') && c && c.draggable) {
      const l = $$('.lane'), to = l[l.indexOf(c.closest('.lane')) + (e.key === ']' ? 1 : -1)];
      if (to) move(c.dataset.key, to.dataset.state, '');
    } else if (e.key === '?') help(); else return;
    e.preventDefault();
  });
  $$('[data-copy]').forEach(b => b.onclick = async () => { const f = b.closest('.copy').querySelector('input'); f.select(); try { await navigator.clipboard.writeText(f.value); b.textContent = 'Copied'; } catch { document.execCommand('copy'); } });
  $$('[data-add]').forEach(b => b.onclick = () => { const f = document.getElementById(b.dataset.add); f.value += (f.value && !/\s$/.test(f.value) ? ' ' : '') + '@' + b.dataset.name + ' '; f.focus(); });
})();
