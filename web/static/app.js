(() => {
  const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)];
  $$('[data-toggle]').forEach(b => b.onclick = () => document.getElementById(b.dataset.toggle).classList.toggle('open'));
  $$('[data-submit]').forEach(s => s.onchange = () => s.form.submit());
  $$('[data-print]').forEach(b => b.onclick = () => print());
  document.addEventListener('submit', e => { const b = e.submitter; if (b && b.dataset.confirm && !confirm(b.dataset.confirm)) e.preventDefault(); });
  const links = $$('aside nav a').filter(a => location.pathname === a.pathname || (!['/app', '/admin'].includes(a.pathname) && location.pathname.startsWith(a.pathname + '/')));
  if (links.length) links.at(-1).classList.add('on');
  if (document.body.classList.contains('app')) {
    const es = new EventSource('/app/live'); window.live = es;
    addEventListener('pagehide', () => es.close()); addEventListener('pageshow', e => { if (e.persisted) location.reload(); });
    es.addEventListener('notification', e => {
      const d = JSON.parse(e.data), u = $('#unread'); u.hidden = false; u.textContent = +(u.textContent || 0) + 1;
      const t = document.createElement('a'); t.className = 'toast'; t.textContent = d.title; t.href = d.href || '/app/notifications'; document.body.append(t); setTimeout(() => t.remove(), 6000);
    });
  }
})();
(() => {
  const $ = id => document.getElementById(id);
  document.querySelectorAll('[data-grow]').forEach(t => { const fit = () => { t.style.height = 'auto'; t.style.height = Math.min(260, t.scrollHeight + 2) + 'px'; }; t.addEventListener('input', fit); fit(); });
  document.querySelectorAll('[data-enter]').forEach(t => t.addEventListener('keydown', e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); t.form.requestSubmit(); } }));
  document.addEventListener('click', e => {
    const c = e.target.closest('.cite'); if (c) { const li = document.getElementById(c.hash.slice(1)); if (li) { e.preventDefault(); document.querySelectorAll('.refs .lit').forEach(x => x.classList.remove('lit')); li.classList.add('lit'); li.querySelector('details').open = true; li.scrollIntoView({ block: 'nearest' }); } }
    document.querySelectorAll('.pop[open]').forEach(d => { if (!d.contains(e.target)) d.open = false; });
  });
  // the editor: Ctrl+S, a warning before losing text, and names after [[
  const box = $('body'), form = $('write');
  if (box && form) {
    const list = $('names'), was = box.value; let sent = false, at = -1, pick = 0, turn = 0;
    form.addEventListener('submit', () => { sent = true; });
    addEventListener('beforeunload', e => { if (!sent && box.value !== was) e.preventDefault(); });
    const hide = () => { list.hidden = true; list.replaceChildren(); at = -1; };
    const take = n => { const org = /\.org$/i.test($('path')?.value || document.querySelector('.write .note').textContent.trim()); const [a, b] = [box.value.slice(0, at), box.value.slice(box.selectionStart)]; const same = n.name === n.title; const t = '[[' + n.name + (same ? '' : (org ? '][' : '|') + n.title.replace(/[[\]|]/g, ' ')) + ']]'; box.value = a + t + b.replace(/^\]\]/, ''); box.focus(); box.selectionStart = box.selectionEnd = a.length + t.length; hide(); };
    box.addEventListener('input', async () => {
      const left = box.value.slice(0, box.selectionStart), i = left.lastIndexOf('[['), q = left.slice(i + 2); const mine = ++turn;
      if (i < 0 || /[\]\n|]/.test(q) || q.length > 60) { hide(); return; }
      at = i; let d; try { d = await (await fetch('/app/names?q=' + encodeURIComponent(q))).json(); } catch { return; }
      if (mine !== turn) return; if (!d.data.length) { list.hidden = true; return; }
      pick = 0; list.replaceChildren(...d.data.map((n, k) => { const li = document.createElement('li'), b = document.createElement('button'); b.type = 'button'; b.textContent = n.title; b.title = n.path; b.onclick = () => take(n); li.append(b); if (!k) li.className = 'on'; return li; })); list.data = d.data; list.hidden = false;
    });
    box.addEventListener('keydown', e => {
      if ((e.ctrlKey || e.metaKey) && e.key === 's') { e.preventDefault(); form.requestSubmit(); return; }
      if (list.hidden) return;
      if (e.key === 'Escape') { e.preventDefault(); hide(); } else if (e.key === 'Enter' || e.key === 'Tab') { e.preventDefault(); take(list.data[pick]); } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); list.children[pick].className = ''; pick = (pick + (e.key === 'ArrowDown' ? 1 : list.children.length - 1)) % list.children.length; list.children[pick].className = 'on'; }
    });
  }
  // questions are answered while the page stays open
  const ask = $('ask'); if (!ask) return;
  const out = $('out'), go = $('go'), q = ask.elements.text; let busy = null;
  ask.addEventListener('submit', async e => {
    e.preventDefault(); if (busy) { busy.abort(); return; } const text = q.value.trim(); if (!text) return;
    const head = document.createElement('p'); head.className = 'asked'; head.textContent = text; const md = document.createElement('div'); md.className = 'md pre wait'; out.replaceChildren(head, md); busy = new AbortController(); go.textContent = 'Stop'; let got = '';
    const on = { text: t => { md.classList.remove('wait'); got += t; md.textContent = got; }, problem: t => { md.classList.remove('wait'); md.textContent = t; }, done: d => { history.replaceState(null, '', '/app/ask/' + d.id); location.reload(); } };
    try {
      const r = await fetch('/app/ask', { method: 'POST', headers: { accept: 'text/event-stream' }, body: new URLSearchParams(new FormData(ask)), signal: busy.signal }); if (r.redirected) { location.reload(); return; }
      if (!(r.headers.get('content-type') || '').includes('event-stream')) throw new Error('bad');
      const rd = r.body.pipeThrough(new TextDecoderStream()).getReader(); let buf = '';
      for (;;) { const { done, value } = await rd.read(); if (done) break; buf += value; let i; while ((i = buf.indexOf('\n\n')) >= 0) { const [n, d] = buf.slice(0, i).split('\ndata: '); buf = buf.slice(i + 2); on[n.replace('event: ', '')]?.(JSON.parse(d)); } }
    } catch (x) { on.problem(x.name === 'AbortError' ? 'Stopped.' : 'The question could not be sent. Please try again.'); }
    busy = null; go.textContent = 'Ask';
  });
})();
