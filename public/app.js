const $ = s => document.querySelector(s);
const api = async (url, opt = {}) => {
  const r = await fetch(url, { headers: { 'Content-Type': 'application/json' }, ...opt });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || r.statusText);
  return j;
};
const fmt = v => v == null ? '—' : new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 }).format(v);

const state = {
  list: [], net: null, orig: null, result: null, dirty: false,
  selected: null, // { kind: 'node'|'link'|'sub', id }
  zoom: null, svg: null, fitFn: null,
};

let toastTimer;
function notify(text) {
  const el = $('#toast');
  el.textContent = text;
  el.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.add('hidden'), 2600);
}

/* ---------- Выдвижные шторки и Dock ---------- */
function setDrawer(name) {
  document.querySelectorAll('.sheet').forEach(s => s.classList.add('hidden'));
  document.querySelectorAll('.dock-btn[data-drawer]').forEach(b => b.classList.toggle('active', b.dataset.drawer === name));
  if (name && name !== 'none') $('#drawer-' + name)?.classList.remove('hidden');
}
document.querySelectorAll('.dock-btn[data-drawer]').forEach(b => b.onclick = () => setDrawer(b.dataset.drawer));
document.querySelectorAll('[data-close]').forEach(b => b.onclick = () => setDrawer('none'));

$('#paramTabs').querySelectorAll('button').forEach(b => b.onclick = () => {
  $('#paramTabs').querySelectorAll('button').forEach(x => x.classList.toggle('active', x === b));
  document.querySelectorAll('.pview').forEach(v => v.classList.toggle('active', v.id === 'pview-' + b.dataset.ptab));
});
$('#anaTabs').querySelectorAll('button').forEach(b => b.onclick = () => {
  $('#anaTabs').querySelectorAll('button').forEach(x => x.classList.toggle('active', x === b));
  document.querySelectorAll('.aview').forEach(v => v.classList.toggle('active', v.id === 'aview-' + b.dataset.atab));
});

/* ---------- Поповер сетей и Модалка ---------- */
$('#btnNetMenu').onclick = e => { e.stopPropagation(); $('#netPopover').classList.toggle('hidden'); };
document.addEventListener('click', e => {
  if (!e.target.closest('#netPopover') && !e.target.closest('#btnNetMenu')) $('#netPopover').classList.add('hidden');
});

const openModal = () => { $('#netPopover').classList.add('hidden'); $('#modalNew').classList.remove('hidden'); };
const closeModal = () => $('#modalNew').classList.add('hidden');
$('#btnOpenNew').onclick = openModal;
$('#btnCloseModal').onclick = closeModal;
$('#modalNew').onclick = e => { if (e.target.id === 'modalNew') closeModal(); };
$('#modalTabs').querySelectorAll('button').forEach(b => b.onclick = () => {
  $('#modalTabs').querySelectorAll('button').forEach(x => x.classList.toggle('active', x === b));
  document.querySelectorAll('.mview').forEach(v => v.classList.toggle('active', v.id === 'mview-' + b.dataset.mtab));
});

/* ---------- Сети ---------- */
function renderNetList() {
  const box = $('#netList');
  if (!state.list.length) { box.innerHTML = '<div style="padding:12px;color:var(--muted)">Нет сетей</div>'; return; }
  box.innerHTML = state.list.map(n => `
    <div class="pop-item ${state.net?.id === n.id ? 'active' : ''}" data-id="${n.id}">
      <div>
        <div class="pop-name">${n.name}</div>
        <div class="pop-sub">${n.nodes} узл. · ${n.links} лин. · ${n.subscribers} аб.${n.last?.realistic != null ? ` · реал ${fmt(+n.last.realistic)}` : ''}</div>
      </div>
      <button class="pop-del" data-del="${n.id}" title="Удалить">✕</button>
    </div>`).join('');
  box.querySelectorAll('.pop-item').forEach(el => el.onclick = e => {
    if (e.target.dataset.del) return;
    $('#netPopover').classList.add('hidden');
    openNet(+el.dataset.id);
  });
  box.querySelectorAll('.pop-del').forEach(btn => btn.onclick = async e => {
    e.stopPropagation();
    const id = +btn.dataset.del;
    if (!confirm('Удалить эту сеть?')) return;
    await api('/api/networks/' + id, { method: 'DELETE' });
    notify('Сеть удалена');
    await refreshList();
  });
}

async function refreshList(selectId) {
  state.list = await api('/api/networks');
  renderNetList();
  if (!state.list.length) {
    state.net = null; state.result = null; state.selected = null;
    $('#curNetName').textContent = 'Нет сетей';
    drawGraph(); renderInspector(); return;
  }
  const id = selectId ?? (state.net && state.list.some(x => x.id === state.net.id) ? state.net.id : state.list[0].id);
  await openNet(id);
}

async function openNet(id) {
  state.net = await api('/api/networks/' + id);
  state.orig = JSON.parse(JSON.stringify(state.net));
  state.result = state.net.lastResult || null;
  state.selected = null;
  setDirty(false);
  $('#curNetName').textContent = state.net.name;
  renderNetList();
  renderTables();
  renderResult();
  loadHistory();
}

/* ---------- Генерация / Импорт / Экспорт ---------- */
$('#btnGen').onclick = async () => {
  try {
    const n = await api('/api/networks/generate', {
      method: 'POST',
      body: JSON.stringify({
        name: $('#gName').value || 'Сеть', nodes: $('#gNodes').value, gateways: $('#gGw').value,
        subscribers: $('#gSubs').value, degree: $('#gDeg').value, seed: $('#gSeed').value, tariff: $('#gTariff').value || undefined,
      }),
    });
    closeModal(); notify('Сеть создана'); await refreshList(n.id);
  } catch (e) { notify(e.message); }
};
$('#btnPickFile').onclick = () => $('#fileIn').click();
$('#fileIn').onchange = async e => {
  const f = e.target.files[0]; if (!f) return;
  try { const n = await api('/api/networks', { method: 'POST', body: await f.text() }); closeModal(); notify('Импортировано'); await refreshList(n.id); }
  catch (err) { notify('Ошибка: ' + err.message); }
  e.target.value = '';
};
$('#btnExport').onclick = () => {
  if (!state.net) return;
  const { name, nodes, links, subscribers, meta } = state.net;
  const subs = subscribers.map(({ id, cust_id, node, guaranteed, requested, weight }) => ({ id, cust_id, node, guaranteed, requested, weight }));
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([JSON.stringify({ name, nodes, links, subscribers: subs, meta }, null, 2)], { type: 'application/json' }));
  a.download = `network_${state.net.id}.json`; a.click();
  notify('JSON сохранён');
};

/* ---------- Правый контекстный инспектор ---------- */
function selectItem(sel) {
  state.selected = sel;
  d3.selectAll('.node').classed('selected', d => sel?.kind === 'node' && d.id === sel.id);
  d3.selectAll('.edge-link').classed('selected', d => sel?.kind === 'link' && d.id === sel.id);
  d3.selectAll('.sub').classed('selected', d => sel?.kind === 'sub' && d.id === sel.id);
  renderInspector();
}

function renderInspector() {
  const box = $('#inspBody');
  if (!state.net) {
    box.innerHTML = '<div class="insp-tag">Старт</div><h3 class="insp-title">Нет активной сети</h3><p class="insp-sub">Нажмите «+ Новая» сверху, чтобы сгенерировать граф.</p>';
    return;
  }
  const { nodes, links, subscribers } = state.net, r = state.result, sel = state.selected;

  // Выбран узел
  if (sel?.kind === 'node') {
    const n = nodes.find(x => x.id === sel.id);
    if (!n) return selectItem(null);
    const load = r?.nodeLoad?.[n.id];
    const pct = load != null ? Math.min(100, Math.round(100 * load / n.capacity)) : 0;
    box.innerHTML = `
      <div class="insp-tag">Узел #${n.id}</div>
      <h3 class="insp-title">${n.type === 'gateway' ? 'Шлюз' : n.type === 'edge' ? 'Узел доступа' : 'Транзитный узел'}</h3>
      ${load != null ? `<div><div class="stat-l">Загрузка: ${fmt(load)} / ${fmt(n.capacity)} (${pct}%)</div><div class="meter" style="margin-top:5px"><i style="width:${pct}%"></i></div></div>` : ''}
      <div class="f"><label>Роль узла</label><select id="inRole"><option value="gateway">Шлюз</option><option value="core">Транзит</option><option value="edge">Доступ</option></select></div>
      <div class="f"><label>Мощность S, Мбит/с</label><input id="inCap" type="number" value="${n.capacity}"></div>
      ${n.type === 'gateway' ? `<div class="f"><label>Канал в Интернет</label><input id="inUp" type="number" value="${n.uplink ?? n.capacity}"></div>` : ''}
      <button class="danger-btn" id="inDel">Удалить узел</button>`;
    $('#inRole').value = n.type;
    $('#inRole').onchange = e => { n.type = e.target.value; setDirty(true); drawGraph(); renderTables(); renderInspector(); };
    $('#inCap').onchange = e => { n.capacity = +e.target.value; setDirty(true); drawGraph(); renderTables(); };
    if ($('#inUp')) $('#inUp').onchange = e => { n.uplink = +e.target.value; setDirty(true); renderTables(); };
    $('#inDel').onclick = () => {
      state.net.nodes = nodes.filter(x => x !== n);
      state.net.links = links.filter(l => l.from !== n.id && l.to !== n.id);
      state.net.subscribers = subscribers.filter(s => s.node !== n.id);
      setDirty(true); selectItem(null); drawGraph(); renderTables();
    };
    return;
  }

  // Выбрана линия
  if (sel?.kind === 'link') {
    const l = links.find(x => x.id === sel.id);
    if (!l) return selectItem(null);
    const f = r?.linkFlows?.[l.id];
    const pct = f ? Math.min(100, Math.round(100 * f.load / l.capacity)) : 0;
    box.innerHTML = `
      <div class="insp-tag">Линия #${l.id}</div>
      <h3 class="insp-title">Узел ${l.from} ↔ Узел ${l.to}</h3>
      ${f ? `<div><div class="stat-l">Загрузка: ${fmt(f.load)} / ${fmt(l.capacity)} (${pct}%)</div><div class="meter" style="margin-top:5px"><i style="width:${pct}%"></i></div><div class="stat-l" style="margin-top:6px">${l.from}→${l.to}: ${fmt(f.forward)} · ${l.to}→${l.from}: ${fmt(f.backward)}</div></div>` : ''}
      <div class="f"><label>Пропускная способность c, Мбит/с</label><input id="ilCap" type="number" value="${l.capacity}"></div>
      <button class="danger-btn" id="ilDel">Удалить линию</button>`;
    $('#ilCap').onchange = e => { l.capacity = +e.target.value; setDirty(true); drawGraph(); renderTables(); };
    $('#ilDel').onclick = () => { state.net.links = links.filter(x => x !== l); setDirty(true); selectItem(null); drawGraph(); renderTables(); };
    return;
  }

  // Выбран абонент
  if (sel?.kind === 'sub') {
    const s = subscribers.find(x => x.id === sel.id);
    if (!s) return selectItem(null);
    box.innerHTML = `
      <div class="insp-tag">Абонент #${s.id}</div>
      <h3 class="insp-title">${s.cname || 'Клиент #' + s.cust_id}</h3>
      <div class="insp-sub">Тариф: ${s.tariff || '—'} · Узел #${s.node}</div>
      ${r?.subFlows ? `<div class="stat-grid"><div class="stat-box"><div class="stat-l">В одиночку</div><div class="stat-v">${fmt(r.optimisticPerSub[s.id])}</div></div><div class="stat-box"><div class="stat-l">Реал. поток</div><div class="stat-v acc">${fmt(r.subFlows[s.id])}</div></div></div>` : ''}
      <div class="g2">
        <div class="f"><label>Договор ≥</label><input id="isG" type="number" value="${s.guaranteed}"></div>
        <div class="f"><label>Запрос ≤</label><input id="isR" type="number" value="${s.requested ?? ''}"></div>
      </div>
      <div class="f"><label>Вес тарифа</label><input id="isW" type="number" step="0.5" value="${s.weight ?? 1}"></div>
      <button class="danger-btn" id="isDel">Отключить абонента</button>`;
    $('#isG').onchange = e => { s.guaranteed = +e.target.value; setDirty(true); renderTables(); };
    $('#isR').onchange = e => { s.requested = e.target.value === '' ? null : +e.target.value; setDirty(true); renderTables(); };
    $('#isW').onchange = e => { s.weight = +e.target.value; setDirty(true); renderTables(); };
    $('#isDel').onclick = () => { state.net.subscribers = subscribers.filter(x => x !== s); setDirty(true); selectItem(null); drawGraph(); renderTables(); };
    return;
  }

  // Обзор сети (ничего не выбрано)
  const bn = r?.bottleneck ? subscribers.find(s => s.id === r.bottleneck) : null;
  box.innerHTML = `
    <div class="insp-tag">Обзор сети</div>
    <h3 class="insp-title">${state.net.name}</h3>
    <div class="insp-sub">${nodes.length} узлов · ${links.length} линий · ${subscribers.length} абонентов</div>
    ${r?.status === 'ok' ? `
      <div class="stat-grid">
        <div class="stat-box"><div class="stat-l">Оптимистич.</div><div class="stat-v">${fmt(r.optimistic)}</div></div>
        <div class="stat-box"><div class="stat-l">Реалистич. v</div><div class="stat-v acc">${fmt(r.realistic)}</div></div>
        <div class="stat-box"><div class="stat-l">Σ поток</div><div class="stat-v">${fmt(r.totalFlow)}</div></div>
        <div class="stat-box"><div class="stat-l">Время</div><div class="stat-v">${r.elapsedMs} мс</div></div>
      </div>
      <div class="stat-box"><div class="stat-l">Узкое место</div><div style="font-weight:600;margin-top:2px">${bn ? `${bn.cname || '#' + bn.cust_id} (узел #${bn.node})` : '—'}</div></div>
    ` : `<div class="stat-box"><div class="stat-l">Статус</div><div style="margin-top:3px;color:var(--muted)">${r?.message || 'Нажмите «▶ Рассчитать» сверху'}</div></div>`}
    <div style="font-size:11.5px;color:var(--muted);line-height:1.5">Кликните по любому узлу, линии или абоненту на карте, чтобы редактировать его параметры.</div>`;
}

/* ---------- Холст (D3) ---------- */
function drawGraph() {
  const svg = d3.select('#svg'); svg.selectAll('*').remove();
  if (!state.net) return;
  const { nodes, links, subscribers } = state.net, res = state.result;
  const byId = new Map(nodes.map(n => [n.id, n]));
  const g = svg.append('g');
  const zoom = d3.zoom().scaleExtent([0.25, 3]).on('zoom', e => g.attr('transform', e.transform));
  svg.call(zoom).on('click', e => { if (e.target === svg.node()) selectItem(null); });
  state.zoom = zoom; state.svg = svg;

  const gws = nodes.filter(n => n.type === 'gateway');
  const inet = g.selectAll('.inet').data(gws, d => d.id).join('g').attr('class', 'inet');
  inet.append('rect').attr('x', -34).attr('y', -15).attr('width', 68).attr('height', 30).attr('rx', 15);
  inet.append('text').attr('text-anchor', 'middle').attr('dy', 4).text('Internet');
  const uplinks = g.selectAll('.uplink').data(gws, d => d.id).join('line').attr('class', 'link uplink').attr('stroke-dasharray', '4 3');

  const color = d3.scaleLinear().domain([0, 0.6, 0.9, 1]).range(['#10b981', '#f59e0b', '#ef4444', '#ef4444']);
  const linkPath = g.selectAll('.edge-link').data(links, d => d.id).join('path')
    .attr('class', d => 'link edge-link' + (state.selected?.kind === 'link' && state.selected.id === d.id ? ' selected' : ''))
    .attr('stroke-width', d => { const f = res?.linkFlows?.[d.id]; return f ? 2 + 4.5 * Math.min(1, f.load / d.capacity) : 2; })
    .attr('stroke', d => { const f = res?.linkFlows?.[d.id]; return f ? color(f.load / d.capacity) : '#94a3b8'; })
    .on('click', (e, d) => { e.stopPropagation(); selectItem({ kind: 'link', id: d.id }); });

  const linkLabels = g.selectAll('.link-label').data(links, d => d.id).join('text').attr('class', 'link-label').attr('text-anchor', 'middle')
    .text(d => { const f = res?.linkFlows?.[d.id]; return f ? `${fmt(f.load)}/${fmt(d.capacity)}` : fmt(d.capacity); });

  const perNode = {};
  subscribers.forEach(s => (perNode[s.node] ??= []).push(s));
  const activeSubs = subscribers.filter(s => byId.has(s.node));
  const subPos = new Map();
  const computeSubPos = () => {
    subPos.clear();
    for (const [nid, arr] of Object.entries(perNode)) {
      const n = byId.get(+nid); if (!n) continue;
      arr.forEach((s, i) => subPos.set(s.id, { x: n.x + 150, y: n.y + (i - (arr.length - 1) / 2) * 26 }));
    }
  };

  const subLinks = g.selectAll('.sublink').data(activeSubs, d => d.id).join('line').attr('class', 'sublink')
    .attr('stroke-width', d => { const f = res?.subFlows?.[d.id]; return f ? 1.2 + 2.5 * Math.min(1, f / (d.requested || 500)) : 1.2; });

  const subNodes = g.selectAll('.sub').data(activeSubs, d => d.id).join('g')
    .attr('class', d => 'sub' + (state.selected?.kind === 'sub' && state.selected.id === d.id ? ' selected' : ''))
    .on('click', (e, d) => { e.stopPropagation(); selectItem({ kind: 'sub', id: d.id }); });
  subNodes.append('circle').attr('r', 6);
  subNodes.append('text').attr('x', 10).attr('dy', 4).text(d => `${d.cname || d.cust_id}${res?.subFlows ? ' · ' + fmt(res.subFlows[d.id]) : ''}`);

  const nodeSel = g.selectAll('.node').data(nodes, d => d.id).join('g')
    .attr('class', d => 'node ' + d.type + (state.selected?.kind === 'node' && state.selected.id === d.id ? ' selected' : ''))
    .on('click', (e, d) => { e.stopPropagation(); selectItem({ kind: 'node', id: d.id }); });
  nodeSel.append('rect').attr('x', -28).attr('y', -18).attr('width', 56).attr('height', 36).attr('rx', 10);
  nodeSel.append('text').attr('text-anchor', 'middle').attr('dy', -2).text(d => d.id);
  nodeSel.append('text').attr('text-anchor', 'middle').attr('dy', 11).style('font-size', '9px').text(d => res?.nodeLoad ? `${fmt(res.nodeLoad[d.id])}/${fmt(d.capacity)}` : `S=${fmt(d.capacity)}`);

  const updatePositions = () => {
    computeSubPos();
    inet.attr('transform', d => `translate(${d.x - 150},${d.y})`);
    uplinks.attr('x1', d => d.x - 116).attr('y1', d => d.y).attr('x2', d => d.x - 28).attr('y2', d => d.y);
    linkPath.attr('d', d => { const a = byId.get(d.from), b = byId.get(d.to); const mx = (a.x + b.x) / 2; return `M${a.x},${a.y} C${mx},${a.y} ${mx},${b.y} ${b.x},${b.y}`; });
    linkLabels.attr('x', d => (byId.get(d.from).x + byId.get(d.to).x) / 2).attr('y', d => (byId.get(d.from).y + byId.get(d.to).y) / 2 - 4);
    subLinks.attr('x1', d => byId.get(d.node).x + 28).attr('y1', d => byId.get(d.node).y).attr('x2', d => subPos.get(d.id).x - 8).attr('y2', d => subPos.get(d.id).y);
    subNodes.attr('transform', d => `translate(${subPos.get(d.id).x},${subPos.get(d.id).y})`);
    nodeSel.attr('transform', d => `translate(${d.x},${d.y})`);
  };

  nodeSel.call(d3.drag()
    .on('drag', (ev, d) => { d.x = ev.x; d.y = ev.y; updatePositions(); })
    .on('end', () => setDirty(true)));
  updatePositions();

  state.fitFn = (animate = true) => {
    const box = g.node().getBBox(), W = svg.node().clientWidth - 310, H = svg.node().clientHeight - 120;
    if (box.width > 0 && box.height > 0 && W > 0 && H > 0) {
      const k = Math.min(1.15, 0.85 * Math.min(W / box.width, H / box.height));
      const t = d3.zoomIdentity.translate(W / 2 - k * (box.x + box.width / 2), H / 2 + 40 - k * (box.y + box.height / 2)).scale(k);
      (animate ? svg.transition().duration(250) : svg).call(zoom.transform, t);
    }
  };
  state.fitFn(false);
}

$('#btnZoomIn').onclick = () => state.svg && state.svg.transition().duration(160).call(state.zoom.scaleBy, 1.25);
$('#btnZoomOut').onclick = () => state.svg && state.svg.transition().duration(160).call(state.zoom.scaleBy, 0.8);
$('#btnZoomFit').onclick = () => state.fitFn && state.fitFn(true);

/* ---------- Таблицы ---------- */
function setDirty(v) { state.dirty = v; $('#dirtyBar').classList.toggle('hidden', !v); }
const num = (v, cb, min = 0) => { const i = document.createElement('input'); i.type = 'number'; i.min = min; i.value = v ?? ''; i.onchange = () => { cb(i.value === '' ? null : +i.value); setDirty(true); drawGraph(); }; return i; };

function renderTables() {
  if (!state.net) return;
  const { nodes, links, subscribers } = state.net;
  const deg = {}; links.forEach(l => { deg[l.from] = (deg[l.from] || 0) + 1; deg[l.to] = (deg[l.to] || 0) + 1; });
  const tb = sel => { const b = $(sel + ' tbody'); b.innerHTML = ''; return b; };
  const row = (b, cells) => { const tr = document.createElement('tr'); cells.forEach(c => { const td = document.createElement('td'); if (c instanceof Node) td.appendChild(c); else td.innerHTML = c ?? ''; tr.appendChild(td); }); b.appendChild(tr); };
  const del = fn => { const bt = document.createElement('button'); bt.className = 'close-btn'; bt.textContent = '✕'; bt.onclick = () => { fn(); setDirty(true); renderTables(); drawGraph(); renderInspector(); }; return bt; };

  const bn = tb('#tNodes');
  for (const n of nodes) {
    const sel = document.createElement('select'); sel.innerHTML = '<option value="gateway">Шлюз</option><option value="core">Транзит</option><option value="edge">Доступ</option>'; sel.value = n.type; sel.onchange = () => { n.type = sel.value; setDirty(true); drawGraph(); renderTables(); };
    row(bn, [`<b>#${n.id}</b>`, sel, num(n.capacity, v => n.capacity = v), n.type === 'gateway' ? num(n.uplink, v => n.uplink = v) : '—', deg[n.id] || 0,
      del(() => { state.net.nodes = nodes.filter(x => x !== n); state.net.links = links.filter(l => l.from !== n.id && l.to !== n.id); state.net.subscribers = subscribers.filter(s => s.node !== n.id); })]);
  }
  const bl = tb('#tLinks');
  for (const l of links) row(bl, [`#${l.id}`, num(l.from, v => l.from = v, 1), num(l.to, v => l.to = v, 1), num(l.capacity, v => l.capacity = v), del(() => state.net.links = links.filter(x => x !== l))]);
  const bs = tb('#tSubs');
  for (const s of subscribers) row(bs, [s.id, `${s.cname || ''} #${s.cust_id}`, `<span class="badge ${s.tariff || ''}">${s.tariff || '—'}</span>`, num(s.node, v => s.node = v, 1), num(s.guaranteed, v => s.guaranteed = v), num(s.requested, v => s.requested = v), num(s.weight ?? 1, v => s.weight = v, 0.1), del(() => state.net.subscribers = subscribers.filter(x => x !== s))]);
}

$('#btnAddNode').onclick = () => { const n = state.net.nodes; const id = Math.max(0, ...n.map(x => x.id)) + 1; const last = n[n.length - 1] || { x: 100, y: 100 }; n.push({ id, type: 'core', capacity: 2000, x: last.x, y: last.y + 110, layer: last.layer ?? 1 }); setDirty(true); renderTables(); drawGraph(); };
$('#btnAddLink').onclick = () => { const l = state.net.links; l.push({ id: Math.max(0, ...l.map(x => x.id)) + 1, from: state.net.nodes[0]?.id || 1, to: state.net.nodes[1]?.id || 2, capacity: 1000 }); setDirty(true); renderTables(); drawGraph(); };
let custRows = [];
$('#custQ').oninput = async () => { custRows = await api('/api/cust?q=' + encodeURIComponent($('#custQ').value)); $('#custPick').innerHTML = custRows.map(c => `<option value="${c.cust_id}">${c.cname} (#${c.cust_id}) · ${c.tariff}</option>`).join(''); };
$('#btnAddSub').onclick = () => { const c = custRows.find(x => x.cust_id == $('#custPick').value); if (!c) return; const s = state.net.subscribers; const edge = state.net.nodes.find(n => n.type === 'edge') || state.net.nodes[0]; s.push({ id: Math.max(0, ...s.map(x => x.id)) + 1, cust_id: c.cust_id, node: edge.id, guaranteed: +c.guaranteed, requested: +c.requested, weight: +c.weight, cname: c.cname, tariff: c.tariff }); setDirty(true); renderTables(); drawGraph(); };
$('#btnSave').onclick = async () => { try { const { nodes, links, subscribers } = state.net; const subs = subscribers.map(({ id, cust_id, node, guaranteed, requested, weight }) => ({ id, cust_id, node, guaranteed, requested, weight })); await api('/api/networks/' + state.net.id, { method: 'PUT', body: JSON.stringify({ nodes, links, subscribers: subs }) }); notify('Сохранено'); await refreshList(state.net.id); } catch (e) { notify(e.message); } };
$('#btnRevert').onclick = () => { state.net = JSON.parse(JSON.stringify(state.orig)); setDirty(false); renderTables(); drawGraph(); renderInspector(); notify('Отменено'); };
api('/api/tariffs').then(t => $('#tTariffs tbody').innerHTML = t.map(r => `<tr><td><span class="badge ${r.tariff}">${r.tariff}</span></td><td class="num">${fmt(+r.month_fee)}</td><td class="num">${r.minutes}</td><td class="num">${fmt(+r.guaranteed)}</td><td class="num">${fmt(+r.requested)}</td><td class="num">${fmt(+r.weight)}</td></tr>`).join(''));

/* ---------- Расчёт ---------- */
$('#btnCalc').onclick = async () => {
  if (!state.net) return;
  if (state.dirty && !confirm('Есть несохранённые изменения. Рассчитать по сохранённой версии?')) return;
  $('#btnCalc').disabled = true;
  try {
    state.result = await api(`/api/networks/${state.net.id}/estimate`, { method: 'POST', body: JSON.stringify({ mode: $('#mode').value, demandCap: $('#demandCap').checked }) });
    notify(state.result.status === 'ok' ? `Готово за ${state.result.elapsedMs} мс` : (state.result.message || state.result.status));
  } catch (e) { notify(e.message); }
  $('#btnCalc').disabled = false;
  renderResult(); loadHistory(); state.list = await api('/api/networks'); renderNetList();
};

function renderResult() {
  const r = state.result, tb = $('#tRes tbody'), msg = $('#calcMsg');
  drawGraph(); renderInspector();
  if (!r) { msg.textContent = 'Запустите расчёт, чтобы увидеть распределение потоков.'; msg.className = 'ana-banner'; tb.innerHTML = ''; return; }
  if (r.status !== 'ok') { msg.textContent = r.message || r.status; msg.className = 'ana-banner bad'; tb.innerHTML = ''; return; }
  msg.textContent = `Решено ${r.nSubscribers + 3} задач за ${r.elapsedMs} мс · Опт: ${fmt(r.optimistic)} · Реал: ${fmt(r.realistic)} · Σ: ${fmt(r.totalFlow)}`;
  msg.className = 'ana-banner ok';
  tb.innerHTML = state.net.subscribers.map(s => {
    const o = r.optimisticPerSub[s.id], f = r.subFlows[s.id], share = o ? Math.round(100 * f / o) : 0;
    return `<tr${s.id === r.bottleneck ? ' style="background:#fef2f2"' : ''}><td>${s.id}</td><td>${s.cname || s.cust_id}</td><td><span class="badge ${s.tariff}">${s.tariff}</span></td><td>#${s.node}</td><td class="num">${fmt(s.guaranteed)}</td><td class="num">${fmt(o)}</td><td class="num"><b>${fmt(f)}</b></td><td><div class="meter" style="min-width:70px"><i style="width:${share}%"></i></div></td></tr>`;
  }).join('');
}

async function loadHistory() {
  if (!state.net) return;
  const h = await api(`/api/networks/${state.net.id}/results`);
  $('#tHist tbody').innerHTML = h.map(r => `<tr><td>${new Date(r.computed_at).toLocaleString('ru-RU')}</td><td>${r.mode === 'weighted' ? 'Взвешенная' : 'Равная'}</td><td>${r.status}</td><td class="num">${fmt(r.optimistic && +r.optimistic)}</td><td class="num">${fmt(r.realistic && +r.realistic)}</td><td class="num">${fmt(r.total_flow && +r.total_flow)}</td><td class="num">${r.elapsed_ms}</td></tr>`).join('');
}

window.addEventListener('resize', drawGraph);
refreshList();