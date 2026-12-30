// 取引リスト画面(支出リストと収入リストを切り替えて表示する)
'use strict';

const scroller = document.getElementById('scroller');
const statusEl = document.getElementById('status');

// 失敗した応答から、本文をメッセージにして status を付けたエラーを作る
async function httpError(res) {
  const err = new Error(await res.text());
  err.status = res.status;
  return err;
}

// 支出リストの列定義(総額は計算で求めるため含めない)
const fields = [
  { key: 'date', type: 'date' },
  { key: 'payee', type: 'text' },
  { key: 'purpose', type: 'text' },
  { key: 'category', type: 'category' },
  { key: 'unitPrice', type: 'number', fmt: formatYen, neg: true },
  { key: 'taxRate', type: 'number', fmt: (n) => n + '%' }, // 消費税率(%)。総額の計算には使わない
  { key: 'quantity', type: 'number', fmt: (n) => 'x ' + n },
  { key: 'note', type: 'text' },
];

// 収入リストの列定義
const incomeFields = [
  { key: 'date', type: 'date' },
  { key: 'source', type: 'text' },
  { key: 'content', type: 'text' },
  { key: 'category', type: 'category' },
  { key: 'amount', type: 'number', fmt: formatYen, neg: true },
  { key: 'note', type: 'text' },
];

// 入力候補(支出先・内容・収入元・収入の内容)。列ごとに datalist を用意し、値を追加すると反映する
const suggestKeys = ['payee', 'purpose', 'source', 'content'];
const suggestSets = {};
for (const k of suggestKeys) {
  suggestSets[k] = new Set();
  const dl = document.createElement('datalist');
  dl.id = 'list-' + k;
  document.body.appendChild(dl);
}
function addSuggestion(key, value) {
  const v = (value || '').trim();
  if (v === '' || suggestSets[key].has(v)) return;
  suggestSets[key].add(v);
  const opt = document.createElement('option');
  opt.value = v;
  document.getElementById('list-' + key).appendChild(opt);
}

// メンバーの一覧(GET /api/members)。起動時に読み込む。支出と収入で共通
let members = [];
// 画面が持つ取引(空行を含む)。分類の自動割り当てで同じ内容の取引を探すのに使う
const transactions = [];
// 画面が持つ収入(空行を含む)
const incomes = [];

// 支出リストと収入リストの設定と、それぞれの分類・ピン留めの一覧(起動時に読み込む)
const EXPENSE = {
  name: 'expense',
  label: '取引',
  api: '/api/transactions',
  catApi: '/api/expense-categories',
  pinApi: '/api/pins',
  items: transactions,
  contentKey: 'purpose', // 分類の自動割り当てに使う内容のフィールド
  categories: [],
  pins: [],
  fields,
  pinKeys: ['payee', 'purpose', 'category'],
  pinTitle: 'ピン留め(支出先・内容・分類の組)',
  weightKeys: ['payer', 'burden'],
  burdenKey: 'burden',
  moneyKey: 'unitPrice', // 日付とともに、入ったら保存する重要フィールド
  hasTotal: true,
  rowsEl: document.getElementById('rows'),
  tables: [document.getElementById('thead-expense'), document.getElementById('table-expense')],
  catTitle: '支出の分類',
  newBlank() {
    return { date: '', payee: '', purpose: '', category: '', unitPrice: 0, taxRate: 0, quantity: 1, note: '', payer: [], burden: defaultBurden(), accountMonth: '' };
  },
  isEmpty(t) {
    return t.date === '' && t.payee === '' && t.purpose === '' && t.category === '' && t.note === '' &&
      t.unitPrice === 0 && t.taxRate === 0 && t.quantity === 1 &&
      t.payer.length === 0 && isDefaultBurden(t.burden);
  },
  // APIが返した取引の欠けた項目を既定値で埋める
  normalize(t) {
    if (t.taxRate === undefined) t.taxRate = 0;
    if (t.category === undefined) t.category = '';
    if (t.accountMonth === undefined) t.accountMonth = '';
    if (!t.payer) t.payer = [];
    if (!t.burden) t.burden = defaultBurden();
    return t;
  },
};
const INCOME = {
  name: 'income',
  label: '収入',
  api: '/api/incomes',
  catApi: '/api/income-categories',
  pinApi: '/api/income-pins',
  items: incomes,
  contentKey: 'content',
  categories: [],
  pins: [],
  fields: incomeFields,
  pinKeys: ['source', 'content', 'category'],
  pinTitle: 'ピン留め(収入元・内容・分類の組)',
  weightKeys: ['receiver', 'attribution'],
  burdenKey: 'attribution',
  moneyKey: 'amount',
  hasTotal: false,
  rowsEl: document.getElementById('income-rows'),
  tables: [document.getElementById('thead-income'), document.getElementById('table-income')],
  catTitle: '収入の分類',
  newBlank() {
    return { date: '', source: '', content: '', category: '', amount: 0, note: '', receiver: [], attribution: defaultBurden(), accountMonth: '' };
  },
  isEmpty(t) {
    return t.date === '' && t.source === '' && t.content === '' && t.category === '' && t.note === '' &&
      t.amount === 0 && t.receiver.length === 0 && isDefaultBurden(t.attribution);
  },
  normalize(t) {
    if (t.category === undefined) t.category = '';
    if (t.accountMonth === undefined) t.accountMonth = '';
    if (!t.receiver) t.receiver = [];
    if (!t.attribution) t.attribution = defaultBurden();
    return t;
  },
};
// 表示中のリスト。開いたときは支出
let mode = EXPENSE;

// 行と同じ組のピン留めを返す(前後の空白は除いて比べる)。無ければ undefined
function findPin(t, m = mode) {
  return m.pins.find((p) => m.pinKeys.every((k) => p[k] === t[k].trim()));
}

// ピン留めの組(支出は支出先・内容・分類、収入は収入元・内容・分類)がすべて空の行はピン留めできない
function isPinKeyEmpty(t, m = mode) {
  return m.pinKeys.every((k) => t[k].trim() === '');
}

// 行の組をピン留め/解除し、表を描き直す(スクロール位置は保つ)
async function togglePin(t, m = mode) {
  try {
    const p = findPin(t, m);
    if (p) {
      const res = await fetch(m.pinApi + '/' + p.id, { method: 'DELETE' });
      if (!res.ok && res.status !== 404) throw new Error(await res.text());
      m.pins = m.pins.filter((x) => x.id !== p.id);
    } else {
      if (isPinKeyEmpty(t, m)) return;
      const body = {};
      for (const k of m.pinKeys) body[k] = t[k];
      const res = await fetch(m.pinApi, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error(await res.text());
      const np = await res.json();
      if (!m.pins.some((x) => x.id === np.id)) m.pins.push(np);
    }
    statusEl.textContent = '';
  } catch (e) {
    statusEl.textContent = 'ピン留めに失敗しました: ' + e.message;
    return;
  }
  if (m !== mode) return;
  const top = scroller.scrollTop;
  renderRows();
  scroller.scrollTop = top;
}

// 分類の判定・アイコンは表示中のリストの分類の一覧で行う(行は表示中のリストのものだけ描くため)
function isValidCategory(name) {
  return mode.categories.some((c) => c.name === name);
}

// 分類のアイコン名(Tabler Icons)。未設定・未定義の分類は空文字
function categoryIcon(name) {
  const c = mode.categories.find((x) => x.name === name);
  return c && c.icon ? c.icon : '';
}

// 分類のアイコン要素。name が空ならアイコンなしの空き(幅だけ取る)にする
function catIconEl(name) {
  const i = document.createElement('i');
  i.className = name ? 'ti ti-' + name + ' cat-icon' : 'cat-icon';
  return i;
}

// ほかの取引のうち同じ内容のもので最も多く使われている分類を返す。無ければ ''
function guessCategory(t, list = mode) {
  const key = list.contentKey;
  const p = t[key].trim();
  if (p === '') return '';
  const counts = new Map();
  for (const o of list.items) {
    if (o === t || o.category === '' || o[key].trim() !== p) continue;
    counts.set(o.category, (counts.get(o.category) || 0) + 1);
  }
  let best = '';
  let max = 0;
  for (const [c, n] of counts) {
    if (n > max) { best = c; max = n; }
  }
  return best;
}

// 日付セルを作る。テキスト入力(parseDate で解釈、解釈できなければ元に戻す)と、
// カレンダーボタンから開く date ピッカー。値が変わったら set を呼ぶ
function buildDateCell(td, get, set) {
  td.className = 'date';
  const input = document.createElement('input');
  input.type = 'text';
  input.value = get();
  input.setAttribute('aria-label', '日付');
  input.addEventListener('focus', () => input.select());
  const picker = document.createElement('input');
  picker.type = 'date';
  picker.className = 'picker';
  picker.tabIndex = -1;
  const btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'ti ti-calendar';
  btn.tabIndex = -1;
  btn.addEventListener('click', () => {
    picker.value = get();
    if (picker.showPicker) picker.showPicker();
  });
  picker.addEventListener('change', () => {
    if (!picker.value) return;
    input.value = picker.value;
    set(picker.value);
  });
  input.addEventListener('change', () => {
    const v = input.value.trim() === '' ? '' : parseDate(input.value);
    if (v === null) {
      input.value = get();
      return;
    }
    input.value = v;
    set(v);
  });
  td.append(btn, input, picker);
}

// 分類セルを作る。自由入力にせず、フォーカスでポップアップメニューを開いて選ばせる。
// 選んで値が変わったら onPick を呼ぶ。locked なら表示だけでメニューを開かない。表示を更新する関数を返す
function buildCategoryCell(td, t, onPick, locked = false) {
  td.className = 'category';
  const cell = document.createElement('div');
  cell.className = locked ? 'cat-cell locked' : 'cat-cell';
  if (!locked) cell.tabIndex = 0;
  const iconEl = catIconEl('');
  const nameEl = document.createElement('span');
  nameEl.className = 'cat-name';
  const warn = document.createElement('i');
  warn.className = 'ti ti-alert-circle cat-warn';
  warn.title = '無効な分類です(分類の一覧にありません)';
  cell.append(iconEl, nameEl, warn);
  td.appendChild(cell);

  const render = () => {
    const icon = categoryIcon(t.category);
    iconEl.className = icon ? 'ti ti-' + icon + ' cat-icon' : 'cat-icon';
    iconEl.hidden = icon === '' && !mode.categories.some((c) => c.icon);
    nameEl.textContent = t.category;
    warn.hidden = t.category === '' || isValidCategory(t.category);
  };

  // メニューはセル(td)の中に絶対配置で置くので、表と一緒にスクロールする
  let menu = null;
  let items = [];
  let active = -1;

  const setActive = (i) => {
    if (active >= 0 && items[active]) items[active].el.classList.remove('active');
    active = i;
    if (active >= 0 && items[active]) {
      items[active].el.classList.add('active');
      items[active].el.scrollIntoView({ block: 'nearest' });
    }
  };

  const close = () => {
    if (!menu) return;
    menu.remove();
    menu = null;
    items = [];
    active = -1;
  };

  const pick = (name) => {
    close();
    if (t.category === name) return;
    t.category = name;
    render();
    onPick();
  };

  const open = () => {
    if (menu) return;
    menu = document.createElement('div');
    menu.className = 'cat-menu';
    // 先頭は分類を外すための項目
    const opts = [{ name: '', label: '(なし)', description: '', icon: '' }, ...mode.categories];
    // どれかにアイコンがあれば、名前の頭をそろえるため全項目にアイコンの枠を置く
    const withIcon = mode.categories.some((c) => c.icon);
    items = opts.map((c, i) => {
      const el = document.createElement('div');
      el.className = 'cat-item';
      const n = document.createElement('span');
      n.className = 'cat-item-name';
      if (withIcon) n.appendChild(catIconEl(c.icon));
      n.append(c.label || c.name);
      el.appendChild(n);
      if (c.description) {
        const d = document.createElement('span');
        d.className = 'cat-item-desc';
        d.textContent = c.description;
        el.appendChild(d);
      }
      // フォーカスをセルに残したまま選ばせる
      el.addEventListener('mousedown', (e) => e.preventDefault());
      el.addEventListener('click', () => pick(c.name));
      menu.appendChild(el);
      return { el, name: c.name };
    });
    td.appendChild(menu);
    setActive(Math.max(0, items.findIndex((x) => x.name === t.category)));
  };

  if (locked) {
    render();
    return render;
  }
  cell.addEventListener('focus', open);
  cell.addEventListener('blur', close);
  cell.addEventListener('click', open);
  cell.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if (menu) { e.preventDefault(); close(); }
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!menu) { open(); return; }
      const d = e.key === 'ArrowDown' ? 1 : -1;
      setActive((active + d + items.length) % items.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (!menu) { open(); return; }
      if (active >= 0) pick(items[active].name);
    }
  });

  render();
  return render;
}

// 立替・負担の既定値
function defaultBurden() { return [{ memberId: 0, weight: 1 }]; }
function isDefaultBurden(b) { return b.length === 1 && b[0].memberId === 0 && b[0].weight === 1; }

// 重みの組の表示名。memberId 0 は家計、一覧に無いメンバーは削除済み
function weightName(id) {
  if (id === 0) return '家計';
  const m = members.find((x) => x.id === id);
  return m ? m.name : '(削除済み)';
}
function isValidWeightId(id) { return id === 0 || members.some((x) => x.id === id); }

// 1件ならその名前、複数なら「A 2 : B 1」の形
function formatWeights(list) {
  if (list.length === 0) return '';
  if (list.length === 1) return weightName(list[0].memberId);
  return list.map((w) => weightName(w.memberId) + ' ' + w.weight).join(' : ');
}

// 対象(家計・メンバー)のアイコン要素。家計は ti-home、アイコン設定済みのメンバーは丸い画像、
// 未設定のメンバーは名前の頭文字、削除済みは ti-user-question
function weightIconEl(id) {
  if (id === 0) {
    const i = document.createElement('i');
    i.className = 'ti ti-home wicon';
    return i;
  }
  const m = members.find((x) => x.id === id);
  if (m && m.icon) {
    const img = document.createElement('img');
    img.className = 'wicon wicon-img';
    img.src = m.icon;
    img.alt = '';
    return img;
  }
  if (!m) {
    const i = document.createElement('i');
    i.className = 'ti ti-user-question wicon';
    return i;
  }
  const s = document.createElement('span');
  s.className = 'wicon wicon-initial';
  s.textContent = Array.from(m.name)[0] || '?';
  return s;
}

// 詳細設定ダイアログ
const wDialog = document.getElementById('weight-dialog');
const wTitle = document.getElementById('weight-title');
const wList = document.getElementById('weight-list');
const wError = document.getElementById('weight-error');
let wOnOk = null;
let wInputs = [];

// rows: [{ memberId, label }]。current: 現在の重みの組。決定で onOk(新しい組) を呼ぶ
function openWeightDialog(title, rows, current, allowEmpty, onOk) {
  wTitle.textContent = title;
  wList.textContent = '';
  wError.textContent = '';
  wInputs = rows.map((r) => {
    const row = document.createElement('label');
    row.className = 'weight-row';
    const name = document.createElement('span');
    name.textContent = r.label;
    const input = document.createElement('input');
    input.type = 'text';
    input.inputMode = 'numeric';
    const cur = current.find((w) => w.memberId === r.memberId);
    input.value = cur ? String(cur.weight) : '';
    input.addEventListener('focus', () => input.select());
    input.addEventListener('input', () => {
      const d = input.value.replace(/[^0-9]/g, '');
      if (d !== input.value) input.value = d;
    });
    row.append(name, input);
    wList.appendChild(row);
    return { memberId: r.memberId, input };
  });
  wOnOk = () => {
    const result = [];
    for (const w of wInputs) {
      const n = parseInt(w.input.value, 10) || 0;
      if (n > 0) result.push({ memberId: w.memberId, weight: n });
    }
    if (result.length === 0 && !allowEmpty) {
      wError.textContent = '1つ以上に重みを入力してください';
      return;
    }
    wDialog.close();
    onOk(result);
  };
  wDialog.showModal();
}
document.getElementById('weight-cancel').addEventListener('click', () => wDialog.close());
document.getElementById('weight-ok').addEventListener('click', () => { if (wOnOk) wOnOk(); });

// 削除確認ダイアログ。「削除」で onOk を呼ぶ。キャンセル・Esc では何もしない
const dDialog = document.getElementById('delete-dialog');
const dTitle = document.getElementById('delete-title');
const dMessage = document.getElementById('delete-message');
let dOnOk = null;
function openDeleteDialog(title, message, onOk) {
  dTitle.textContent = title;
  dMessage.textContent = message;
  dOnOk = onOk;
  dDialog.showModal();
}
document.getElementById('delete-cancel').addEventListener('click', () => dDialog.close());
document.getElementById('delete-ok').addEventListener('click', () => {
  dDialog.close();
  if (dOnOk) dOnOk();
});

// 重みの組の列の見出し。受領は立替、帰属は負担と同じ扱いにする
const weightLabels = { payer: '立替', burden: '負担', receiver: '受領', attribution: '帰属' };

// 立替(key='payer')・負担(key='burden')、受領(key='receiver')・帰属(key='attribution')のセルを作る。
// 分類セルと同じ形のポップアップメニューで、メンバー(負担・帰属は先頭に家計)と「詳細設定」を選ばせる。
// 選んで値が変わったら onPick を呼ぶ。locked なら表示だけでメニューを開かない
function buildWeightCell(td, t, key, onPick, isShown = () => true, locked = false) {
  const isBurden = key === 'burden' || key === 'attribution';
  td.className = 'category weight';
  const cell = document.createElement('div');
  cell.className = locked ? 'cat-cell locked' : 'cat-cell';
  if (!locked) cell.tabIndex = 0;
  const nameEl = document.createElement('span');
  nameEl.className = 'cat-name';
  const warn = document.createElement('i');
  warn.className = 'ti ti-alert-circle cat-warn';
  warn.title = '削除済みのメンバーが含まれています';
  cell.append(nameEl, warn);
  td.appendChild(cell);

  const render = () => {
    const list = t[key];
    nameEl.textContent = '';
    nameEl.title = formatWeights(list);
    if (!isShown()) {
      nameEl.title = '';
      warn.hidden = true;
      return;
    }
    for (const w of list) {
      const part = document.createElement('span');
      part.className = 'wpart';
      part.title = weightName(w.memberId);
      part.appendChild(weightIconEl(w.memberId));
      if (list.length > 1) part.append(String(w.weight));
      nameEl.appendChild(part);
    }
    warn.hidden = t[key].every((w) => isValidWeightId(w.memberId));
  };

  let menu = null;
  let items = [];
  let active = -1;

  const setActive = (i) => {
    if (active >= 0 && items[active]) items[active].el.classList.remove('active');
    active = i;
    if (active >= 0 && items[active]) {
      items[active].el.classList.add('active');
      items[active].el.scrollIntoView({ block: 'nearest' });
    }
  };

  const close = () => {
    if (!menu) return;
    menu.remove();
    menu = null;
    items = [];
    active = -1;
  };

  const set = (list) => {
    t[key] = list;
    render();
    onPick();
  };

  const detail = () => {
    const rows = [];
    if (isBurden) rows.push({ memberId: 0, label: '家計' });
    for (const m of members) rows.push({ memberId: m.id, label: m.name });
    for (const w of t[key]) {
      if (!isValidWeightId(w.memberId)) rows.push({ memberId: w.memberId, label: weightName(w.memberId) });
    }
    openWeightDialog(weightLabels[key] + 'の詳細設定', rows, t[key], !isBurden, (list) => {
      set(list);
      close(); // ダイアログを閉じるとセルにフォーカスが戻りメニューが開くので閉じておく
    });
  };

  const pick = (opt) => {
    close();
    if (opt.detail) { detail(); return; }
    const cur = t[key];
    if (cur.length === 1 && cur[0].memberId === opt.memberId && cur[0].weight === 1) return;
    set([{ memberId: opt.memberId, weight: 1 }]);
  };

  const open = () => {
    if (menu) return;
    menu = document.createElement('div');
    menu.className = 'cat-menu';
    const opts = [];
    if (isBurden) opts.push({ memberId: 0, label: '家計' });
    for (const m of members) opts.push({ memberId: m.id, label: m.name });
    opts.push({ detail: true, label: '詳細設定' });
    items = opts.map((o) => {
      const el = document.createElement('div');
      el.className = 'cat-item';
      const n = document.createElement('span');
      n.className = 'cat-item-name';
      n.textContent = o.label;
      if (!o.detail) n.prepend(weightIconEl(o.memberId));
      el.appendChild(n);
      el.addEventListener('mousedown', (e) => e.preventDefault());
      el.addEventListener('click', () => pick(o));
      menu.appendChild(el);
      return { el, opt: o };
    });
    td.appendChild(menu);
    const cur = t[key];
    const single = cur.length === 1 && cur[0].weight === 1 ? cur[0].memberId : null;
    const idx = items.findIndex((x) => single !== null && !x.opt.detail && x.opt.memberId === single);
    // 1人で重み1でなければ(または該当メンバーが無ければ)詳細設定を選ぶ
    setActive(idx >= 0 ? idx : items.length - 1);
  };

  if (locked) {
    render();
    return render;
  }
  cell.addEventListener('focus', open);
  cell.addEventListener('blur', close);
  cell.addEventListener('click', open);
  cell.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if (menu) { e.preventDefault(); close(); }
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!menu) { open(); return; }
      const d = e.key === 'ArrowDown' ? 1 : -1;
      setActive((active + d + items.length) % items.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (!menu) { open(); return; }
      if (active >= 0) pick(items[active].opt);
    }
  });

  render();
  return render;
}

// 日付入力を YYYY-MM-DD に直す。解釈できない・実在しない場合は null
function parseDate(text, now = new Date()) {
  const s = text.trim();
  let y, m, d;
  let r;
  if ((r = /^(\d{4})(\d{2})(\d{2})$/.exec(s))) {
    [, y, m, d] = r;
  } else if ((r = /^(\d{4})[-/](\d{1,2})[-/](\d{1,2})$/.exec(s))) {
    [, y, m, d] = r;
  } else if ((r = /^(\d{2})(\d{2})$/.exec(s)) || (r = /^(\d{1,2})[-/](\d{1,2})$/.exec(s))) {
    y = now.getFullYear();
    [, m, d] = r;
  } else {
    return null;
  }
  y = Number(y); m = Number(m); d = Number(d);
  const dt = new Date(y, m - 1, d);
  if (dt.getFullYear() !== y || dt.getMonth() !== m - 1 || dt.getDate() !== d) return null;
  return String(y).padStart(4, '0') + '-' + String(m).padStart(2, '0') + '-' + String(d).padStart(2, '0');
}

// 金額を表示用に整える。負数は -¥1,234 の形にする
function formatYen(n) {
  return (n < 0 ? '-' : '') + '¥' + Math.abs(n).toLocaleString('en-US');
}

// 単価が未入力(0)のときは総額を表示しない(支出のみ)
function formatTotal(t) {
  return t.unitPrice === 0 ? '' : formatYen(t.unitPrice * t.quantity);
}

// 表示中のリストに行(取引・収入)を追加して描画する
function addRow(t) {
  mode.normalize(t);
  mode.items.push(t);
  renderRow(t);
}

// 表示中のリストの行を描画する(items には触れない)。t.id が無ければ入力前の空行で、入力を始めた時点でサーバーに作成する。
// placeholder が真なら、ピン留めした組のプレースホルダー行として描く。重要フィールドが入るまで保存せず、
// 入ったら作って items に加える(下に空行は足さない)
function renderRow(t, placeholder = false) {
  // 行を描いたときのリスト。保存などの非同期の処理はこのリストに対して行う
  const m = mode;
  // 表示月がロック中(未確定以外)なら、集計に影響する項目の編集と行の削除をさせない
  const locked = isLocked();
  // 最後にサーバーと一致していた内容。ロック中の月への変更を拒否(409)されたら、これに戻す
  let saved = JSON.stringify(t);
  const tr = document.createElement('tr');
  if (placeholder) tr.className = 'placeholder';
  let creating = t.id === undefined ? null : Promise.resolve();
  // 未保存の行では、初期値のままの件数と負担(帰属)を表示しない(利用者が操作したら表示する)
  const touched = { quantity: false, [m.burdenKey]: false };
  const isShown = (key) => creating !== null || touched[key];
  const renders = {};
  // 左端のピン留めボタン。保存済みの行とプレースホルダー行にだけ出す
  const gripTd = document.createElement('td');
  gripTd.className = 'grip';
  const gripBtn = document.createElement('button');
  gripBtn.type = 'button';
  gripBtn.className = 'ti ti-grip-vertical';
  gripBtn.title = '掴んで上下に動かす';
  gripBtn.setAttribute('aria-label', '行を動かす');
  gripBtn.addEventListener('pointerdown', (e) => startRowDrag(e, tr, gripBtn));
  tr._t = t;
  const pinTd = document.createElement('td');
  pinTd.className = 'pin';
  const pinBtn = document.createElement('button');
  pinBtn.type = 'button';
  pinBtn.tabIndex = -1;
  const updatePin = () => {
    const pinned = findPin(t, m) !== undefined;
    pinBtn.className = 'ti ' + (pinned ? 'ti-pinned pinned' : 'ti-pin');
    pinBtn.title = pinned ? 'ピン留めを解除' : m.pinTitle;
    pinBtn.disabled = !pinned && isPinKeyEmpty(t, m);
  };
  pinBtn.addEventListener('click', () => togglePin(t, m));
  if (t.id !== undefined || placeholder) pinTd.appendChild(pinBtn);
  if (t.id !== undefined && !placeholder) gripTd.appendChild(gripBtn);
  tr.append(gripTd, pinTd);
  const delTd = document.createElement('td');
  delTd.className = 'del';
  const delBtn = document.createElement('button');
  delBtn.type = 'button';
  delBtn.className = 'ti ti-trash';
  delBtn.title = '削除';
  if (t.id !== undefined && !locked) delTd.appendChild(delBtn);

  const showStatus = (msg) => { statusEl.textContent = msg; };

  // 取引(収入)を作る。計上月は作った時点で選択中の月にする(以後の PUT でもこの値を送る)
  const create = () => {
    t.accountMonth = viewMonth;
    creating = (async () => {
      try {
        const res = await fetch(m.api, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ accountMonth: t.accountMonth }),
        });
        if (!res.ok) throw await httpError(res);
        t.id = (await res.json()).id;
        showStatus('');
      } catch (e) {
        creating = null;
        showStatus('追加に失敗しました: ' + e.message);
        throw e;
      }
    })();
    return creating;
  };

  // 重要フィールド(日付と、支出は単価・収入は金額)が入っているか
  const hasKey = () => t.date !== '' || t[m.moneyKey] !== 0;

  // 空行に重要フィールドが入力されたら取引を作って通常の行にして、下に新しい空行を出す
  const activate = () => {
    if (locked || creating || !hasKey()) return;
    create().catch(() => {});
    for (const k in renders) renders[k]();
    delTd.appendChild(delBtn);
    pinTd.appendChild(pinBtn);
    gripTd.appendChild(gripBtn);
    if (placeholder) {
      placeholder = false;
      tr.classList.remove('placeholder');
      m.items.push(t);
      return;
    }
    if (m !== mode) return;
    addRow(m.newBlank());
    scrollToBottom();
  };

  const remove = async () => {
    try {
      if (creating) await creating;
      if (t.id !== undefined) {
        const res = await fetch(m.api + '/' + t.id, { method: 'DELETE' });
        if (!res.ok) throw await httpError(res);
      }
      tr.remove();
      const i = m.items.indexOf(t);
      if (i >= 0) m.items.splice(i, 1);
      showStatus('');
    } catch (e) {
      showStatus('削除に失敗しました: ' + e.message);
    }
  };
  delBtn.addEventListener('click', () => {
    const info = [t.date, t[m.pinKeys[0]], t[m.pinKeys[1]]].filter((x) => x).join(' ');
    openDeleteDialog(m.label + 'の削除', info ? '「' + info + '」を削除しますか?' : 'この' + m.label + 'を削除しますか?', remove);
  });

  tr.addEventListener('input', activate);
  tr.addEventListener('input', updatePin);
  tr.addEventListener('focusout', (ev) => {
    if (ev.relatedTarget && tr.contains(ev.relatedTarget)) return;
    // 作成済みで中身が空に戻った行は消す(未入力の末尾の空行は残す)
    // ロック中の月では消さない
    if (!locked && creating && m.isEmpty(t)) remove();
  });

  const totalTd = document.createElement('td');
  totalTd.className = 'total';
  // 総額は支出リストだけの列
  const updateTotal = () => { if (m.hasTotal) totalTd.textContent = formatTotal(t); };

  // 行を最後にサーバーと一致していた内容に戻して表を描き直す。未保存の行は一覧から外す
  const revert = async () => {
    // 別の画面で状態が変わった場合に備えて、月の状態も取り直す(失敗しても今の状態のまま描き直す)
    await reloadMonthStates().catch(() => {});
    const prev = JSON.parse(saved);
    for (const k of Object.keys(prev)) {
      if (k !== 'id' && k !== 'accountMonth') t[k] = prev[k];
    }
    if (t.id === undefined) {
      const i = m.items.indexOf(t);
      if (i >= 0) m.items.splice(i, 1);
    }
    if (m === mode) {
      const top = scroller.scrollTop;
      renderRows();
      scroller.scrollTop = top;
    }
  };

  const save = async () => {
    try {
      if (!creating) {
        // 重要フィールドが入るまでは画面側で保持する。ロック中の月には作らない
        if (!hasKey() || locked) return;
        await create();
      }
      await creating;
      const body = JSON.stringify(t);
      const res = await fetch(m.api + '/' + t.id, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body,
      });
      if (!res.ok) throw await httpError(res);
      saved = body;
      statusEl.textContent = '';
    } catch (e) {
      if (e.status === 409) {
        await revert();
        statusEl.textContent = '確定済みの月のため保存できませんでした: ' + e.message;
        return;
      }
      statusEl.textContent = '保存に失敗しました: ' + e.message;
    }
  };

  // 分類セルの表示を更新する(分類セルを作った時点で差し替える)
  let renderCategory = () => {};

  for (const f of m.fields) {
    if (f.key === 'note') {
      if (m.hasTotal) tr.appendChild(totalTd);
      for (const key of m.weightKeys) {
        const isBurden = key === m.burdenKey;
        const wtd = document.createElement('td');
        const rd = buildWeightCell(wtd, t, key, () => {
          if (isBurden) { touched[key] = true; rd(); }
          activate();
          save();
        }, isBurden ? () => isShown(key) : undefined, locked);
        if (isBurden) renders[key] = rd;
        tr.appendChild(wtd);
      }
    }
    const td = document.createElement('td');
    if (f.type === 'category') {
      renderCategory = buildCategoryCell(td, t, () => {
        updatePin();
        activate();
        save();
      }, locked);
      tr.appendChild(td);
      continue;
    }
    if (f.type === 'date') {
      buildDateCell(td, () => t.date, (v) => {
        t.date = v;
        activate();
        save();
      });
      tr.appendChild(td);
      continue;
    }
    const isNote = f.key === 'note';
    const input = document.createElement(isNote ? 'textarea' : 'input');
    const isNum = f.type === 'number';
    if (isNote) input.rows = 1;
    else input.type = 'text';
    // ロック中の月では、集計に影響する数値(単価・件数・金額)を読み取り専用にする
    if (locked && (f.key === 'quantity' || f.key === m.moneyKey)) input.readOnly = true;
    const show = () => {
      input.value = t[f.key] === 0 || (f.key === 'quantity' && !isShown('quantity')) ? '' : f.fmt(t[f.key]);
    };
    if (f.key === 'quantity') renders.quantity = show;
    if (isNum) {
      td.className = 'num';
      input.inputMode = 'numeric';
      show();
      input.addEventListener('focus', () => {
        input.value = t[f.key] === 0 || (f.key === 'quantity' && !isShown('quantity')) ? '' : String(t[f.key]);
        input.select();
      });
      input.addEventListener('blur', show);
    } else {
      input.value = t[f.key];
    }
    if (suggestKeys.includes(f.key)) {
      input.setAttribute('list', 'list-' + f.key);
      addSuggestion(f.key, t[f.key]);
      input.addEventListener('change', () => addSuggestion(f.key, t[f.key]));
    }
    if (!isNum) {
      input.addEventListener('focus', () => input.select());
    }
    if (f.key === 'quantity') {
      let dirty = false;
      input.addEventListener('keydown', (e) => {
        if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
        e.preventDefault();
        if (input.readOnly) return;
        // 空欄(未表示)のときは、最初の操作で初期値の 1 にする
        const n = isShown('quantity') ? Math.max(1, t.quantity + (e.key === 'ArrowUp' ? 1 : -1)) : 1;
        touched.quantity = true;
        input.value = String(n);
        input.dispatchEvent(new Event('input'));
        dirty = true;
        input.select();
      });
      input.addEventListener('change', () => { dirty = false; });
      input.addEventListener('blur', () => {
        if (dirty) { dirty = false; save(); }
      });
    }
    input.addEventListener('input', () => {
      if (f.key === 'quantity') touched.quantity = true;
      if (isNum) {
        // 単価・金額だけは先頭の - を受け付ける(割引など)
        const neg = f.neg === true && input.value.trim().startsWith('-');
        const digits = input.value.replace(/[^0-9]/g, '');
        const text = (neg ? '-' : '') + digits;
        if (text !== input.value) input.value = text;
        t[f.key] = (parseInt(digits, 10) || 0) * (neg ? -1 : 1);
        if (f.key === 'quantity' && t.quantity < 1) t.quantity = 1;
      } else {
        t[f.key] = input.value;
      }
      updateTotal();
    });
    if (f.key === m.contentKey) {
      // 分類が空なら、同じ内容のほかの取引で最も多い分類を割り当てる(直後の save で保存される)
      input.addEventListener('change', () => {
        if (locked || t.category !== '') return; // ロック中の月では分類を変えない
        const c = guessCategory(t, m);
        if (c === '') return;
        t.category = c;
        renderCategory();
        updatePin();
      });
    }
    input.addEventListener('change', () => {
      if (isNote) {
        t.note = t.note.trim();
        input.value = t.note;
        input.dispatchEvent(new Event('input'));
      }
      if (f.key === 'quantity' && t.quantity < 1) t.quantity = 1;
      save();
    });
    if (isNote) {
      // 非フォーカス時は1行表示(省略あり)。全文は title で見せる。編集中は textarea を広げて重ねる
      td.className = 'note';
      const view = document.createElement('div');
      view.className = 'note-view';
      const first = document.createElement('span');
      first.className = 'note-first';
      const more = document.createElement('span');
      more.className = 'note-more';
      more.textContent = '…';
      view.append(first, more);
      const refreshNote = () => {
        const lines = t.note.split(/\r?\n/);
        first.textContent = lines[0];
        more.hidden = lines.length < 2;
        td.title = t.note;
      };
      const grow = () => {
        input.style.height = 'auto';
        input.style.height = Math.max(input.scrollHeight, td.clientHeight) + 'px';
      };
      refreshNote();
      input.addEventListener('input', () => { refreshNote(); grow(); });
      input.addEventListener('focus', grow);
      input.addEventListener('blur', () => { input.style.height = ''; });
      td.append(view, input);
      tr.appendChild(td);
      continue;
    }
    td.appendChild(input);
    tr.appendChild(td);
  }
  tr.appendChild(delTd);
  updateTotal();
  updatePin();
  m.rowsEl.appendChild(tr);
}

// 見出しの表を入れた headWrap(overflow: hidden)を、明細のスクロール領域 body に合わせる。
// 本体の縦スクロールバーの幅だけ headWrap の右の罫線を太くして表の幅をそろえ、横スクロールの位置を同期させる。
// スクロールバーの出入りで body の内側の幅が変わるので、body と中身の大きさの変化を監視して測り直す
function linkHeader(headWrap, body) {
  const sync = () => {
    const cs = getComputedStyle(body);
    const bar = body.offsetWidth - body.clientWidth - parseFloat(cs.borderLeftWidth) - parseFloat(cs.borderRightWidth);
    headWrap.style.borderRightWidth = Math.max(0, bar) + 'px';
    headWrap.scrollLeft = body.scrollLeft;
  };
  body.addEventListener('scroll', () => { headWrap.scrollLeft = body.scrollLeft; });
  const ro = new ResizeObserver(sync);
  ro.observe(body);
  for (const el of body.children) ro.observe(el);
  sync();
}
linkHeader(document.getElementById('thead-wrap'), scroller);

function scrollToBottom() {
  scroller.scrollTop = scroller.scrollHeight;
}

// リスト(取引・収入)を全件読み込む。表示中のリストなら表を描き直す
async function loadItems(m) {
  const res = await fetch(m.api);
  if (!res.ok) throw new Error(await res.text());
  m.items.length = 0;
  for (const t of await res.json()) {
    m.items.push(m.normalize(t));
    for (const k of suggestKeys) if (k in t) addSuggestion(k, t[k]);
  }
  if (m === mode) renderRows();
}

// 表示月(YYYY-MM)
function currentMonthStr() {
  const d = new Date();
  return d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0');
}
let viewMonth = currentMonthStr();
const monthPicker = document.getElementById('month-picker');
monthPicker.value = viewMonth;

// 表示中のリストについて、計上月が選択月の行と計上月が空の行だけ行を作り直し、末尾に空行を置く
function renderRows() {
  const m = mode;
  const items = m.items;
  // 未入力の空行は作り直すので一覧から外す
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].id === undefined && m.isEmpty(items[i])) items.splice(i, 1);
  }
  // 重要フィールド待ちで入力途中の行は残す(その行が末尾の入力行になる)
  const pending = items.some((t) => t.id === undefined);
  m.rowsEl.textContent = '';
  // 日付ではなく計上月で絞る。計上月が空の行(移行前からある日付が空の行と保存前の行)はどの月にも出す
  const inMonth = (t) => t.accountMonth === '' || t.accountMonth === viewMonth;
  // ロック中の月では、プレースホルダー行と末尾の空行の代わりに、末尾にロック行を出す
  const locked = isLocked();
  // ピン留めした組の取引がその月に無ければ、プレースホルダー行を先頭に出す(保存前の入力途中の行は対象外)。
  // 保存済みの行は手動の順(items の順)のまま出す
  for (const p of locked ? [] : m.pins) {
    const has = items.some((t) => t.id !== undefined && inMonth(t) && findPin(t, m) === p);
    if (!has) {
      const t = m.newBlank();
      for (const k of m.pinKeys) t[k] = p[k];
      renderRow(t, true);
    }
  }
  for (const t of items) {
    if (inMonth(t)) renderRow(t);
  }
  if (locked) renderLockRow(m);
  else if (!pending) addRow(m.newBlank());
}

// ロック中の月の表の末尾に、追加できないことを示す行を出す
function renderLockRow(m) {
  const tr = document.createElement('tr');
  tr.className = 'lock-row';
  const td = document.createElement('td');
  // 掴む部分・ピン留め・各列・総額・立替と負担(受領と帰属)・削除
  td.colSpan = 3 + m.fields.length + (m.hasTotal ? 1 : 0) + m.weightKeys.length;
  const icon = document.createElement('i');
  icon.className = 'ti ti-lock';
  td.append(icon, '確定済みのため編集できません');
  tr.appendChild(td);
  m.rowsEl.appendChild(tr);
}

// リストの表示中の月の保存済みの行(items の順)
function monthSaved(m) {
  return m.items.filter((t) => t.id !== undefined && (t.accountMonth === '' || t.accountMonth === viewMonth));
}

// リストの表示中の月の保存済みの行を list の順にする。ほかの行の位置は変えない
function applyMonthOrder(m, list) {
  const set = new Set(list);
  let k = 0;
  for (let i = 0; i < m.items.length; i++) {
    if (set.has(m.items[i])) m.items[i] = list[k++];
  }
}

// リストの表示中の月の保存済みの行のIDを今の順で保存する(支出は取引、収入は収入の並べ替えAPI)。
// 失敗したら prev の並びに戻す
async function saveOrder(m, prev) {
  try {
    const res = await fetch(m.api + '/order', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(monthSaved(m).map((t) => t.id)),
    });
    if (!res.ok) throw new Error(await res.text());
    statusEl.textContent = '';
  } catch (e) {
    m.items.splice(0, m.items.length, ...prev);
    if (m === mode) {
      const top = scroller.scrollTop;
      renderRows();
      scroller.scrollTop = top;
    }
    statusEl.textContent = '並べ替えの保存に失敗しました: ' + e.message;
  }
}

// 自動ソート(表示中のリスト)。ピン留め → 日付(空は後ろ) → 今の手動の順
async function autoSort() {
  const m = mode;
  const prev = m.items.slice();
  const list = monthSaved(m).map((t, i) => ({ t, i }));
  list.sort((a, b) => {
    const pa = findPin(a.t, m) !== undefined ? 0 : 1;
    const pb = findPin(b.t, m) !== undefined ? 0 : 1;
    if (pa !== pb) return pa - pb;
    const da = a.t.date, db = b.t.date;
    if (da !== db) {
      if (da === '') return 1;
      if (db === '') return -1;
      return da < db ? -1 : 1;
    }
    return a.i - b.i;
  });
  applyMonthOrder(m, list.map((x) => x.t));
  const top = scroller.scrollTop;
  renderRows();
  scroller.scrollTop = top;
  await saveOrder(m, prev);
}
document.getElementById('auto-sort').addEventListener('click', autoSort);
document.getElementById('auto-sort-income').addEventListener('click', autoSort);

// 取引行のドラッグ中の状態。ドラッグ中でなければ null
let rowDrag = null;

// 掴む部分の pointerdown でドラッグを始める(分類設定の startCatDrag と同じ作り)。
// 動かす間は transform だけを変え、離したときに1回だけ DOM と表示中のリストの items の順を入れ替える。
// 動かせるのは保存済みの行どうしの間だけで、プレースホルダー行と末尾の空行の間や下には入れない
function startRowDrag(e, row, grip) {
  if (rowDrag || !e.isPrimary || (e.pointerType === 'mouse' && e.button !== 0)) return;
  e.preventDefault();
  grip.focus();
  const m = mode;
  const rowsEl = m.rowsEl;
  const rows = [...rowsEl.children].filter((r) => r._t && r._t.id !== undefined && !r.classList.contains('placeholder'));
  const from = rows.indexOf(row);
  if (from < 0) return;
  const baseTop = () => scroller.getBoundingClientRect().top - scroller.clientTop;
  const contentY = (clientY) => clientY - baseTop() + scroller.scrollTop;
  const tops = rows.map((r) => r.getBoundingClientRect().top - baseTop() + scroller.scrollTop);
  const hs = rows.map((r) => r.getBoundingClientRect().height);
  const mids = rows.map((r, i) => tops[i] + hs[i] / 2);
  const h = hs[from];
  const last = rows.length - 1;
  const minDy = tops[0] - tops[from];
  const maxDy = tops[last] + hs[last] - h - tops[from];
  const d = { pointerId: e.pointerId, clientY: e.clientY, startY: contentY(e.clientY), to: from, raf: 0 };
  rowDrag = d;
  grip.setPointerCapture(e.pointerId);
  rowsEl.classList.add('dragging');
  row.classList.add('lifted');

  const update = () => {
    const dy = Math.min(maxDy, Math.max(minDy, contentY(d.clientY) - d.startY));
    row.style.transform = `translateY(${dy}px)`;
    const top = tops[from] + dy;
    const bottom = top + h;
    let to = from;
    while (to > 0 && top < mids[to - 1]) to--;
    while (to < last && bottom > mids[to + 1]) to++;
    d.to = to;
    rows.forEach((r, i) => {
      if (i === from) return;
      let shift = 0;
      if (from < to && i > from && i <= to) shift = -h;
      if (to < from && i >= to && i < from) shift = h;
      r.style.transform = shift ? `translateY(${shift}px)` : '';
    });
  };
  // #scroller の上端・下端に近づけたら自動でスクロールする
  const autoScroll = () => {
    d.raf = 0;
    const rect = scroller.getBoundingClientRect();
    const edge = Math.min(40, rect.height / 4);
    let v = 0;
    if (d.clientY < rect.top + edge) v = -Math.ceil((rect.top + edge - d.clientY) / 4);
    else if (d.clientY > rect.bottom - edge) v = Math.ceil((d.clientY - (rect.bottom - edge)) / 4);
    if (v === 0) return;
    const before = scroller.scrollTop;
    scroller.scrollTop += Math.max(-20, Math.min(20, v));
    if (scroller.scrollTop !== before) update();
    d.raf = requestAnimationFrame(autoScroll);
  };
  const onMove = (ev) => {
    if (ev.pointerId !== d.pointerId) return;
    d.clientY = ev.clientY;
    update();
    if (!d.raf) d.raf = requestAnimationFrame(autoScroll);
  };
  const finish = (commit) => {
    if (rowDrag !== d) return;
    rowDrag = null;
    if (d.raf) cancelAnimationFrame(d.raf);
    grip.removeEventListener('pointermove', onMove);
    grip.removeEventListener('pointerup', onUp);
    grip.removeEventListener('pointercancel', onCancel);
    grip.removeEventListener('lostpointercapture', onCancel);
    rowsEl.classList.remove('dragging');
    row.classList.remove('lifted');
    for (const r of rows) r.style.transform = '';
    if (commit && d.to !== from) {
      const prev = m.items.slice();
      rowsEl.insertBefore(row, d.to > from ? rows[d.to].nextSibling : rows[d.to]);
      const list = rows.map((r) => r._t);
      const [t] = list.splice(from, 1);
      list.splice(d.to, 0, t);
      applyMonthOrder(m, list);
      grip.focus();
      saveOrder(m, prev);
    }
  };
  const onUp = (ev) => {
    if (ev.pointerId !== d.pointerId) return;
    d.clientY = ev.clientY;
    update();
    finish(true);
  };
  const onCancel = (ev) => {
    if (ev.pointerId !== d.pointerId) return;
    finish(false);
  };
  grip.addEventListener('pointermove', onMove);
  grip.addEventListener('pointerup', onUp);
  grip.addEventListener('pointercancel', onCancel);
  grip.addEventListener('lostpointercapture', onCancel);
}

// 月の状態の選択UI。分類と同じ形のポップアップメニュー
const MONTH_STATES = [
  { value: 'open', label: '未確定', icon: 'ti-pencil' },
  { value: 'agreed', label: '合意済み', icon: 'ti-thumb-up' },
  { value: 'settled', label: '精算済み', icon: 'ti-cash-check' },
];
// 未確定以外の月の状態 { 'YYYY-MM': 'agreed' }
let monthStates = {};
const stateSelect = document.getElementById('state-select');
const stateCell = document.createElement('div');
stateCell.className = 'cat-cell state-cell';
stateCell.tabIndex = 0;
stateCell.setAttribute('role', 'button');
const stateIconEl = document.createElement('i');
const stateNameEl = document.createElement('span');
stateCell.append(stateIconEl, stateNameEl);
stateSelect.appendChild(stateCell);

function monthStateOf(m) { return monthStates[m] || 'open'; }
// 月がロック中(未確定以外)か。ロック中の月では集計結果が変わる編集をさせない
function isLocked(m = viewMonth) { return monthStateOf(m) !== 'open'; }
// 月の状態を読み込み直す
async function reloadMonthStates() {
  const res = await fetch('/api/month-states');
  if (!res.ok) throw new Error(await res.text());
  monthStates = {};
  for (const x of (await res.json()) || []) monthStates[x.month] = x.state;
  renderMonthState();
}

function renderMonthState() {
  const s = MONTH_STATES.find((x) => x.value === monthStateOf(viewMonth));
  stateIconEl.className = 'ti ' + s.icon;
  stateNameEl.textContent = s.label;
  stateCell.title = '月の状態: ' + s.label;
  stateCell.dataset.state = s.value;
}

{
  let menu = null;
  let items = [];
  let active = -1;
  const setActive = (i) => {
    if (active >= 0 && items[active]) items[active].el.classList.remove('active');
    active = i;
    if (active >= 0 && items[active]) items[active].el.classList.add('active');
  };
  const close = () => {
    if (!menu) return;
    menu.remove();
    menu = null;
    items = [];
    active = -1;
  };
  const pick = async (value) => {
    close();
    const month = viewMonth;
    const prev = monthStateOf(month);
    if (prev === value) return;
    const apply = (v) => {
      if (v === 'open') delete monthStates[month]; else monthStates[month] = v;
      if (month !== viewMonth) return;
      renderMonthState();
      // 支出・収入のリストの表示中なら、ロックの有無を反映して描き直す
      if (!monthlyView && !summaryView && !graphView) {
        const top = scroller.scrollTop;
        renderRows();
        scroller.scrollTop = top;
      }
    };
    apply(value);
    try {
      const res = await fetch('/api/month-states/' + month, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ state: value }),
      });
      if (!res.ok) throw new Error(await res.text());
      statusEl.textContent = '';
    } catch (e) {
      apply(prev);
      statusEl.textContent = '月の状態の保存に失敗しました: ' + e.message;
    }
  };
  const open = () => {
    if (menu) return;
    menu = document.createElement('div');
    menu.className = 'cat-menu';
    items = MONTH_STATES.map((s) => {
      const el = document.createElement('div');
      el.className = 'cat-item';
      const n = document.createElement('span');
      n.className = 'cat-item-name';
      const ic = document.createElement('i');
      ic.className = 'cat-icon ti ' + s.icon;
      n.append(ic, s.label);
      el.appendChild(n);
      el.addEventListener('mousedown', (e) => e.preventDefault());
      el.addEventListener('click', () => pick(s.value));
      menu.appendChild(el);
      return { el, value: s.value };
    });
    stateSelect.appendChild(menu);
    setActive(Math.max(0, items.findIndex((x) => x.value === monthStateOf(viewMonth))));
  };
  stateCell.addEventListener('focus', open);
  stateCell.addEventListener('blur', close);
  stateCell.addEventListener('click', open);
  stateCell.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if (menu) { e.preventDefault(); close(); }
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!menu) { open(); return; }
      const d = e.key === 'ArrowDown' ? 1 : -1;
      setActive((active + d + items.length) % items.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (!menu) { open(); return; }
      if (active >= 0) pick(items[active].value);
    }
  });
  monthPicker.addEventListener('change', close);
  renderMonthState();
}

function setMonth(m) {
  if (!/^\d{4}-\d{2}$/.test(m)) {
    monthPicker.value = viewMonth;
    return;
  }
  viewMonth = m;
  monthPicker.value = m;
  renderMonthState();
  if (summaryView) {
    renderSummary();
    return;
  }
  renderRows();
  scrollToBottom();
}

function shiftMonth(d) {
  const [y, m] = viewMonth.split('-').map(Number);
  const dt = new Date(y, m - 1 + d, 1);
  setMonth(String(dt.getFullYear()).padStart(4, '0') + '-' + String(dt.getMonth() + 1).padStart(2, '0'));
}
monthPicker.addEventListener('change', () => setMonth(monthPicker.value));
document.getElementById('month-prev').addEventListener('click', () => shiftMonth(-1));
document.getElementById('month-next').addEventListener('click', () => shiftMonth(1));

// 表示の切り替え。収入/支出のリストと月次表がある。
// mode は最後に表示したリスト(収入/支出)のまま保ち、月次表は monthlyView、当月サマリは summaryView、グラフは graphView で表す
let monthlyView = false;
let summaryView = false;
let graphView = false;
const summaryEl = document.getElementById('summary-view');
const graphEl = document.getElementById('graph-view');
const graphChart = document.getElementById('graph-chart');
const monthlyTables = [document.getElementById('thead-monthly'), document.getElementById('table-monthly')];
const modeButtons = {
  monthly: document.getElementById('mode-monthly'),
  graph: document.getElementById('mode-graph'),
  summary: document.getElementById('mode-summary'),
  expense: document.getElementById('mode-expense'),
  income: document.getElementById('mode-income'),
};

// 計上月ごとの安定/臨時収入・固定費/変動費を、最も古い月から最も新しい月まで(間の月は0円で)並べる。
// 分類が空・一覧に無いものは「固定」OFF として扱う。総収入・総支出は内訳の合計
function monthlySummary() {
  const zero = () => ({ stableIncome: 0, extraIncome: 0, fixedExpense: 0, variableExpense: 0 });
  const sums = new Map();
  const add = (month, key, v) => {
    if (!month) return;
    if (!sums.has(month)) sums.set(month, zero());
    sums.get(month)[key] += v;
  };
  const isFixed = (m, name) => name !== '' && m.categories.some((c) => c.name === name && c.fixed === true);
  for (const t of transactions) {
    add(t.accountMonth, isFixed(EXPENSE, t.category) ? 'fixedExpense' : 'variableExpense', t.unitPrice * t.quantity);
  }
  for (const t of incomes) {
    add(t.accountMonth, isFixed(INCOME, t.category) ? 'stableIncome' : 'extraIncome', t.amount);
  }
  if (!sums.size) return [];
  const keys = [...sums.keys()].sort();
  const toIdx = (k) => { const [y, m] = k.split('-').map(Number); return y * 12 + m - 1; };
  const rows = [];
  for (let i = toIdx(keys[0]); i <= toIdx(keys[keys.length - 1]); i++) {
    const k = String(Math.floor(i / 12)).padStart(4, '0') + '-' + String(i % 12 + 1).padStart(2, '0');
    const r = sums.get(k) || zero();
    rows.push({ month: k, ...r, income: r.stableIncome + r.extraIncome, expense: r.fixedExpense + r.variableExpense });
  }
  return rows;
}

function renderMonthly() {
  const tbody = document.getElementById('monthly-rows');
  tbody.textContent = '';
  for (const r of monthlySummary()) {
    const tr = document.createElement('tr');
    const cells = [r.month, null, r.income, r.stableIncome, r.extraIncome, r.expense, r.fixedExpense, r.variableExpense];
    cells.forEach((v, i) => {
      const td = document.createElement('td');
      if (i === 1) {
        // 月の状態(表示だけ。ボタンと同じアイコン・色)
        const s = MONTH_STATES.find((x) => x.value === monthStateOf(r.month));
        const badge = document.createElement('span');
        badge.className = 'state-cell state-badge';
        badge.dataset.state = s.value;
        const ic = document.createElement('i');
        ic.className = 'ti ' + s.icon;
        const nm = document.createElement('span');
        nm.textContent = s.label;
        badge.append(ic, nm);
        td.appendChild(badge);
        td.className = 'state';
      } else {
        td.textContent = i === 0 ? v : formatYen(v);
        if (i > 0) td.className = 'num';
      }
      tr.appendChild(td);
    });
    tbody.appendChild(tr);
  }
}

// 表示月の収入・支出を、固定/変動の区分と分類ごとに集計する。
// 分類の並びは一覧の表示順で、金額0の分類も出す。分類が空・一覧に無いものは変動側に入れ、末尾に別行で出す
function monthSummary(kind) {
  const isIncome = kind === INCOME;
  const items = isIncome ? incomes : transactions;
  const amountOf = (t) => (isIncome ? t.amount : t.unitPrice * t.quantity);
  const mk = () => ({ rows: [], total: 0 });
  const fixed = mk();
  const variable = mk();
  const byName = new Map();
  for (const c of kind.categories) {
    const sec = c.fixed === true ? fixed : variable;
    const row = { name: c.name, icon: c.icon || '', amount: 0 };
    sec.rows.push(row);
    byName.set(c.name, row);
  }
  const extra = new Map();
  for (const t of items) {
    if (!t.accountMonth || t.accountMonth !== viewMonth) continue;
    const v = amountOf(t);
    const row = byName.get(t.category);
    if (t.category !== '' && row) {
      row.amount += v;
      (kind.categories.find((c) => c.name === t.category).fixed === true ? fixed : variable).total += v;
      continue;
    }
    const label = t.category === '' ? '(分類なし)' : t.category + '(削除済み)';
    if (!extra.has(label)) extra.set(label, { name: label, icon: '', amount: 0 });
    extra.get(label).amount += v;
    variable.total += v;
  }
  for (const r of extra.values()) variable.rows.push(r);
  return { fixed, variable, total: fixed.total + variable.total };
}

function renderSummary() {
  summaryEl.textContent = '';
  const el = (tag, cls, text) => {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  };
  const side = (cls, title, s, names) => {
    const box = el('div', 'sum-side ' + cls);
    const head = el('div', 'sum-head');
    head.append(el('div', 'sum-title', title), el('div', 'sum-total', formatYen(s.total)));
    const tables = el('div', 'sum-tables');
    [[names[0], s.fixed], [names[1], s.variable]].forEach(([n, sec]) => {
      const t = el('table', 'sum-table');
      const th = el('tr', 'sum-th');
      th.append(el('td', 'sum-name', n), el('td', 'sum-amt', formatYen(sec.total)));
      t.appendChild(th);
      for (const r of sec.rows) {
        const tr = el('tr', 'sum-row');
        const nameTd = el('td', 'sum-name');
        if (r.icon || sec.rows.some((x) => x.icon)) nameTd.appendChild(catIconEl(r.icon));
        nameTd.appendChild(document.createTextNode(r.name));
        tr.append(nameTd, el('td', 'sum-amt', formatYen(r.amount)));
        t.appendChild(tr);
      }
      tables.appendChild(el('div', 'sum-col', '')).appendChild(t);
    });
    box.append(head, tables);
    return box;
  };
  summaryEl.append(
    side('sum-income', '総収入', monthSummary(INCOME), ['固定', '変動']),
    side('sum-expense', '総支出', monthSummary(EXPENSE), ['固定費', '変動費']),
  );
}

// グラフに含める区分(安定収入・臨時収入・固定費・変動費)の ON/OFF
const graphToggles = {
  stableIncome: document.getElementById('graph-stable'),
  extraIncome: document.getElementById('graph-extra'),
  fixedExpense: document.getElementById('graph-fixed'),
  variableExpense: document.getElementById('graph-variable'),
};
for (const cb of Object.values(graphToggles)) cb.addEventListener('change', () => renderGraph());
window.addEventListener('resize', () => {
  if (graphView) renderGraph();
});
const GRAPH_COLORS = { incomeLine: '#34a853', incomeFill: '#c8e6c9', fixed: '#4f81f0', variable: '#e2402f' };

// 目盛りの間隔を 1・2・5×10^n から選び、最大値を覆う目盛りの上端と間隔を返す
function niceScale(max) {
  if (max <= 0) return { top: 10000, step: 2500 };
  const rough = max / 4;
  const mag = Math.pow(10, Math.floor(Math.log10(rough)));
  const step = [1, 2, 2.5, 5, 10].map((f) => f * mag).find((v) => v >= rough);
  return { top: Math.ceil(max / step) * step, step };
}

// 計上月ごとの収入(背景の階段状の線と面)と支出(固定費・変動費を下から積んだ棒)を重ねた SVG を描く。
// 収入はONにした区分の合計、支出はONにした区分だけを積む
function renderGraph() {
  graphChart.textContent = '';
  const rows = monthlySummary();
  if (!rows.length) {
    const p = document.createElement('p');
    p.className = 'graph-empty';
    p.textContent = 'データがありません';
    graphChart.appendChild(p);
    return;
  }
  const on = Object.fromEntries(Object.entries(graphToggles).map(([k, cb]) => [k, cb.checked]));
  const data = rows.map((r) => {
    const fixed = on.fixedExpense ? r.fixedExpense : 0;
    const variable = on.variableExpense ? r.variableExpense : 0;
    return {
      month: r.month,
      income: (on.stableIncome ? r.stableIncome : 0) + (on.extraIncome ? r.extraIncome : 0),
      fixed,
      variable,
      expense: fixed + variable,
    };
  });
  const NS = 'http://www.w3.org/2000/svg';
  const mk = (tag, attrs, parent) => {
    const e = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
    if (parent) parent.appendChild(e);
    return e;
  };
  const W = Math.max(480, Math.floor(graphChart.clientWidth || 0));
  const H = 420;
  const m = { left: 96, right: 16, top: 36, bottom: 32 };
  const pw = W - m.left - m.right;
  const ph = H - m.top - m.bottom;
  // 負数(割引の多い月など)があっても目盛りは0から上だけにし、負の部分は0として描く
  const max = Math.max(0, ...data.map((d) => Math.max(d.income, d.expense)));
  const { top, step } = niceScale(max);
  const band = pw / data.length;
  const x = (i) => m.left + i * band;
  const y = (v) => m.top + ph - (Math.max(0, Math.min(v, top)) / top) * ph;
  const svg = mk('svg', { width: W, height: H, viewBox: `0 0 ${W} ${H}`, class: 'graph-svg', role: 'img', 'aria-label': '月別の収入と支出のグラフ' });

  // 縦軸の目盛りと横の補助線
  for (let v = 0; v <= top + step / 2; v += step) {
    mk('line', { x1: m.left, x2: m.left + pw, y1: y(v), y2: y(v), class: 'graph-grid' }, svg);
    mk('text', { x: m.left - 6, y: y(v), class: 'graph-ylabel' }, svg).textContent = formatYen(v);
  }

  // 収入: 階段状の線と、その下を薄く塗った面
  if (on.stableIncome || on.extraIncome) {
    let line = '';
    data.forEach((d, i) => {
      line += `${i ? 'L' : 'M'}${x(i)},${y(d.income)}L${x(i + 1)},${y(d.income)}`;
    });
    mk('path', { d: `${line}L${x(data.length)},${y(0)}L${x(0)},${y(0)}Z`, fill: GRAPH_COLORS.incomeFill, class: 'graph-income-area' }, svg);
    mk('path', { d: line, fill: 'none', stroke: GRAPH_COLORS.incomeLine, 'stroke-width': 2, class: 'graph-income-line' }, svg);
  }

  // 支出: 下から固定費・変動費の順に積んだ棒。月ごとの内訳は title で出す
  const bw = band * 0.65;
  data.forEach((d, i) => {
    const g = mk('g', { class: 'graph-bar' + (d.expense > d.income ? ' over' : '') }, svg);
    const bx = x(i) + (band - bw) / 2;
    let base = 0;
    for (const [v, color] of [[d.fixed, GRAPH_COLORS.fixed], [d.variable, GRAPH_COLORS.variable]]) {
      if (v > 0) {
        mk('rect', { x: bx, y: y(base + v), width: bw, height: Math.max(0, y(base) - y(base + v)), fill: color }, g);
        base += v;
      }
    }
    // 棒の無い月でも内訳を見られるよう、帯全体に透明な当たり判定を置く
    mk('rect', { x: x(i), y: m.top, width: band, height: ph, fill: 'transparent' }, g);
    const lines = [d.month];
    if (on.stableIncome || on.extraIncome) lines.push('収入 ' + formatYen(d.income));
    if (on.fixedExpense || on.variableExpense) lines.push('支出 ' + formatYen(d.expense));
    if (on.fixedExpense) lines.push('  固定費 ' + formatYen(d.fixed));
    if (on.variableExpense) lines.push('  変動費 ' + formatYen(d.variable));
    if ((on.stableIncome || on.extraIncome) && (on.fixedExpense || on.variableExpense)) {
      lines.push('収支 ' + formatYen(d.income - d.expense));
    }
    mk('title', {}, g).textContent = lines.join('\n');
  });

  // 横軸と月のラベル(重ならないよう間引く)。支出が収入を超えた月のラベルは赤字にする
  mk('line', { x1: m.left, x2: m.left + pw, y1: y(0), y2: y(0), class: 'graph-axis' }, svg);
  const every = Math.max(1, Math.ceil(64 / band));
  data.forEach((d, i) => {
    if (i % every) return;
    const over = d.expense > d.income;
    mk('text', { x: x(i) + band / 2, y: m.top + ph + 18, class: 'graph-xlabel' + (over ? ' over' : '') }, svg).textContent = d.month;
  });

  // 凡例
  const legend = [
    ['総収入', GRAPH_COLORS.incomeLine, on.stableIncome || on.extraIncome],
    ['固定費', GRAPH_COLORS.fixed, on.fixedExpense],
    ['変動費', GRAPH_COLORS.variable, on.variableExpense],
  ];
  const lg = mk('g', { class: 'graph-legend' }, svg);
  let lx = m.left;
  for (const [label, color, enabled] of legend) {
    const item = mk('g', { opacity: enabled ? 1 : 0.35 }, lg);
    mk('rect', { x: lx, y: 10, width: 12, height: 12, rx: 2, fill: color }, item);
    mk('text', { x: lx + 18, y: 16, class: 'graph-legend-label' }, item).textContent = label;
    lx += 18 + label.length * 14 + 20;
  }
  graphChart.appendChild(svg);
}

// 表示する表とボタンの見た目を変える。表示月はそのまま保つ。kind は 'list' | 'monthly' | 'summary' | 'graph'
function showView(kind, m) {
  const monthly = kind === 'monthly';
  const summary = kind === 'summary';
  const graph = kind === 'graph';
  const viewEls = (s, mo, g, mm) => (s ? [summaryEl] : mo ? monthlyTables : g ? [graphEl] : mm.tables);
  const oldTables = viewEls(summaryView, monthlyView, graphView, mode);
  const old = mode;
  monthlyView = monthly;
  summaryView = summary;
  graphView = graph;
  mode = m;
  for (const el of oldTables) el.hidden = true;
  if (old !== m) old.rowsEl.textContent = '';
  for (const el of viewEls(summary, monthly, graph, m)) el.hidden = false;
  for (const [name, b] of Object.entries(modeButtons)) {
    const on = kind !== 'list' ? name === kind : name === m.name;
    b.classList.toggle('selected', on);
    b.setAttribute('aria-pressed', String(on));
  }
  // 表示月のUIとインポート系のボタンは月次表とグラフでは隠す。
  // レシート取り込みと取引インポートは支出リストの表示中だけ出す
  document.querySelector('.month-picker-group').hidden = monthly || graph;
  stateSelect.hidden = monthly || graph;
  document.getElementById('receipt-open').hidden = kind !== 'list' || m !== EXPENSE;
  document.getElementById('settings-wrap').hidden = kind !== 'list';
  closeSettingsMenu();
  if (graph) {
    renderGraph();
    scroller.scrollTop = 0;
    return;
  }
  if (summary) {
    renderSummary();
    scroller.scrollTop = 0;
    return;
  }
  if (monthly) {
    renderMonthly();
    scroller.scrollTop = 0;
    return;
  }
  updateCatColWidth();
  renderRows();
  scrollToBottom();
}
function setMode(m) {
  if (m === mode && !monthlyView && !summaryView && !graphView) return;
  showView('list', m);
}
modeButtons.graph.addEventListener('click', () => {
  if (!graphView) showView('graph', mode);
});
modeButtons.monthly.addEventListener('click', () => {
  if (!monthlyView) showView('monthly', mode);
});
modeButtons.summary.addEventListener('click', () => {
  if (!summaryView) showView('summary', mode);
});
modeButtons.expense.addEventListener('click', () => setMode(EXPENSE));
modeButtons.income.addEventListener('click', () => setMode(INCOME));

// 表示中のリストの分類列の幅を、最長の分類名と見出し(分類+設定ボタン)に合わせる。
// 見出しは CSS で折り返さないようにしてあり、実際に描画された中身の幅を測る。
// 列幅(table-layout: fixed)はセルの padding と罫線を含むので、それも足す。
// 隠れている表の見出しは測れないので、リストを切り替えたときにも測り直す
function updateCatColWidth() {
  const m = mode;
  // 見出しの表と明細の表の両方の colgroup にある
  const cols = m.tables.flatMap((el) => [...el.querySelectorAll('col.col-cat')]);
  const th = m.tables[0].querySelector('th.th-cat');
  if (!cols.length || !th) return;
  const range = document.createRange();
  range.selectNodeContents(th);
  const thStyle = getComputedStyle(th);
  const headW = range.getBoundingClientRect().width
    + parseFloat(thStyle.paddingLeft) + parseFloat(thStyle.paddingRight)
    + parseFloat(thStyle.borderLeftWidth) + parseFloat(thStyle.borderRightWidth);
  const ctx = document.createElement('canvas').getContext('2d');
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
  ctx.font = getComputedStyle(document.querySelector('table')).font;
  let nameW = 0;
  const anyIcon = m.categories.some((c) => c.icon);
  for (const c of m.categories) {
    // アイコンは 1.1rem 幅で、名前との間を 0.3rem 空ける(.cat-cell の gap)
    const iconW = anyIcon ? 1.4 * rem : 0;
    nameW = Math.max(nameW, ctx.measureText(c.name).width + iconW);
  }
  const cellW = m.categories.length ? nameW + rem + 2 : 0; // セルの padding と罫線
  const w = Math.ceil(Math.max(headW, cellW)) + 'px';
  for (const col of cols) col.style.width = w;
  document.documentElement.style.setProperty('--cat-w', w);
}

// アイコンフォントなどの読み込みが終わると見出しの幅が変わるので、測り直す
document.fonts.ready.then(updateCatColWidth);

async function load() {
  try {
    const urls = ['/api/month-states', '/api/members', EXPENSE.catApi, EXPENSE.pinApi, INCOME.catApi, INCOME.pinApi];
    let states;
    const list = await Promise.all(urls.map(async (u) => {
      const res = await fetch(u);
      if (!res.ok) throw new Error(await res.text());
      return res.json();
    }));
    [states, members, EXPENSE.categories, EXPENSE.pins, INCOME.categories, INCOME.pins] = list;
    monthStates = {};
    for (const x of states || []) monthStates[x.month] = x.state;
    renderMonthState();
    updateCatColWidth();
    await Promise.all([loadItems(EXPENSE), loadItems(INCOME)]);
    scrollToBottom();
  } catch (e) {
    statusEl.textContent = '読み込みに失敗しました: ' + e.message;
  }
}

// 分類設定ダイアログ(支出の分類と収入の分類で共通)
const expCatDialog = document.getElementById('exp-cat-dialog');
const expCatTitle = document.getElementById('exp-cat-title');
const expCatList = document.getElementById('exp-cat-list');
const expCatError = document.getElementById('exp-cat-error');
// 編集中の一覧。id は既存の分類のみ持つ
let expCatDraft = [];
// 編集中の分類のリスト(EXPENSE / INCOME)
let catTarget = EXPENSE;

function addExpCatRow(c) {
  const row = document.createElement('li');
  row.className = 'cat-trow';
  const grip = document.createElement('button');
  grip.type = 'button';
  grip.className = 'cat-grip ti ti-grip-vertical';
  const gripSlot = document.createElement('span');
  gripSlot.className = 'grip-slot';
  // アイコンを選ぶボタン。押すとアイコン選択ダイアログを開く
  const iconBtn = document.createElement('button');
  iconBtn.type = 'button';
  iconBtn.className = 'cat-icon-btn';
  const iconSlot = document.createElement('span');
  iconSlot.className = 'icon-slot';
  const renderIcon = () => {
    iconBtn.textContent = '';
    const i = document.createElement('i');
    if (c.icon) {
      i.className = 'ti ti-' + c.icon;
      iconBtn.title = 'アイコン: ' + c.icon;
    } else {
      // アイコンなしは薄い点線の枠で示す
      i.className = 'ti ti-square-dashed no-icon';
      iconBtn.title = 'アイコンなし';
    }
    iconBtn.setAttribute('aria-label', iconBtn.title + '(変更する)');
    iconBtn.appendChild(i);
  };
  renderIcon();
  iconBtn.addEventListener('click', () => {
    openIconPicker(c.icon, (icon) => {
      c.icon = icon;
      renderIcon();
    });
  });
  const name = document.createElement('input');
  name.type = 'text';
  name.placeholder = '分類名';
  name.value = c.name;
  const desc = document.createElement('input');
  desc.type = 'text';
  desc.placeholder = '説明';
  desc.value = c.description;
  // 固定(固定費・固定収入)を切り替えるボタン。値は編集中の一覧に持ち、決定のときに送る
  const fixedBtn = document.createElement('button');
  fixedBtn.type = 'button';
  const fixedSlot = document.createElement('span');
  fixedSlot.className = 'fixed-slot';
  const renderFixed = () => {
    fixedBtn.className = 'ti ' + (c.fixed ? 'ti-pinned fixed' : 'ti-pin');
    fixedBtn.title = c.fixed ? '固定を解除' : '固定にする';
    fixedBtn.setAttribute('aria-label', '固定');
    fixedBtn.setAttribute('aria-pressed', c.fixed ? 'true' : 'false');
  };
  renderFixed();
  fixedBtn.addEventListener('click', () => {
    c.fixed = !c.fixed;
    renderFixed();
  });
  const del = document.createElement('button');
  del.type = 'button';
  del.className = 'ti ti-trash';
  del.title = '削除';
  const delSlot = document.createElement('span');
  delSlot.className = 'del-slot';
  const setGripLabel = () => {
    const label = '「' + name.value + '」を動かす';
    grip.title = label;
    grip.setAttribute('aria-label', label);
  };
  setGripLabel();
  const isBlank = c.id === undefined && c.name === '' && c.description === '';
  // 末尾の空行は掴む部分・アイコン・固定・削除ボタンを出さない(動かせず、ほかの行もその下へは入らない)
  let active = !isBlank;
  if (active) {
    gripSlot.appendChild(grip);
    iconSlot.appendChild(iconBtn);
    fixedSlot.appendChild(fixedBtn);
    delSlot.appendChild(del);
  }
  row.append(gripSlot, fixedSlot, iconSlot, name, desc, delSlot);
  expCatList.appendChild(row);
  expCatDraft.push(c);

  row.addEventListener('input', () => {
    c.name = name.value;
    c.description = desc.value;
    setGripLabel();
    if (!active) {
      active = true;
      gripSlot.appendChild(grip);
      iconSlot.appendChild(iconBtn);
      fixedSlot.appendChild(fixedBtn);
      delSlot.appendChild(del);
      addExpCatRow({ name: '', description: '', icon: '', fixed: false });
    }
  });
  del.addEventListener('click', () => {
    row.remove();
    expCatDraft.splice(expCatDraft.indexOf(c), 1);
  });
  bindRowMove(row, grip, expCatList, () => expCatDraft);
}

// 掴む部分に、ドラッグとキーボード(上下キー)による行の並べ替えを付ける。
// list は行(li)の並ぶ ul、getDraft は編集中の配列(行と同じ並び)を返す。末尾の空行は動かさない
function bindRowMove(row, grip, list, getDraft) {
  grip.addEventListener('pointerdown', (e) => startCatDrag(e, row, grip, list, getDraft));
  grip.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
    e.preventDefault();
    if (expCatDrag) return;
    const draft = getDraft();
    const rows = [...list.children];
    const i = rows.indexOf(row);
    // 掴んだ行は DOM から外さず隣の行を動かす(フォーカスを保つため)。末尾の空行とは入れ替えない
    const j = e.key === 'ArrowUp' ? i - 1 : i + 1;
    if (j < 0 || j >= rows.length - 1) return;
    if (j < i) list.insertBefore(rows[j], row.nextSibling);
    else list.insertBefore(rows[j], row);
    [draft[i], draft[j]] = [draft[j], draft[i]];
    row.scrollIntoView({ block: 'nearest' });
  });
}

// 分類・メンバーの行のドラッグ中の状態。ドラッグ中でなければ null
let expCatDrag = null;

// 掴む部分の pointerdown でドラッグを始める。動かす間は transform だけを変え、
// 離したときに1回だけ DOM と expCatDraft の順を入れ替える
function startCatDrag(e, row, grip, list, getDraft) {
  if (expCatDrag || !e.isPrimary || (e.pointerType === 'mouse' && e.button !== 0)) return;
  e.preventDefault();
  grip.focus();
  const all = [...list.children];
  const rows = all.slice(0, -1); // 末尾の空行は動かさない
  const from = rows.indexOf(row);
  if (from < 0) return;
  const listTop = () => list.getBoundingClientRect().top - list.clientTop;
  const contentY = (clientY) => clientY - listTop() + list.scrollTop;
  const tops = rows.map((r) => r.offsetTop);
  const mids = rows.map((r, i) => tops[i] + r.offsetHeight / 2);
  const h = row.offsetHeight;
  const minDy = tops[0] - tops[from];
  const maxDy = tops[rows.length - 1] + rows[rows.length - 1].offsetHeight - h - tops[from];
  const d = {
    pointerId: e.pointerId,
    clientY: e.clientY,
    startY: contentY(e.clientY),
    to: from,
    raf: 0,
  };
  expCatDrag = d;
  grip.setPointerCapture(e.pointerId);
  list.classList.add('dragging');
  row.classList.add('lifted');

  const update = () => {
    const dy = Math.min(maxDy, Math.max(minDy, contentY(d.clientY) - d.startY));
    row.style.transform = `translateY(${dy}px)`;
    // 掴んだ行の上端が上の行の中点を越えたら上へ、下端が下の行の中点を越えたら下へ入れる。
    // 動く量は端の行の位置までに抑えているが、端の行の中点は必ず越えられる
    const top = tops[from] + dy;
    const bottom = top + h;
    let to = from;
    while (to > 0 && top < mids[to - 1]) to--;
    while (to < rows.length - 1 && bottom > mids[to + 1]) to++;
    d.to = to;
    rows.forEach((r, i) => {
      if (i === from) return;
      let shift = 0;
      if (from < to && i > from && i <= to) shift = -h;
      if (to < from && i >= to && i < from) shift = h;
      r.style.transform = shift ? `translateY(${shift}px)` : '';
    });
  };
  // 一覧の上端・下端に近づけたら自動でスクロールする
  const autoScroll = () => {
    d.raf = 0;
    const rect = list.getBoundingClientRect();
    const edge = Math.min(40, rect.height / 4);
    let v = 0;
    if (d.clientY < rect.top + edge) v = -Math.ceil((rect.top + edge - d.clientY) / 4);
    else if (d.clientY > rect.bottom - edge) v = Math.ceil((d.clientY - (rect.bottom - edge)) / 4);
    if (v === 0) return;
    const before = list.scrollTop;
    list.scrollTop += Math.max(-20, Math.min(20, v));
    if (list.scrollTop !== before) update();
    d.raf = requestAnimationFrame(autoScroll);
  };
  const onMove = (ev) => {
    if (ev.pointerId !== d.pointerId) return;
    d.clientY = ev.clientY;
    update();
    if (!d.raf) d.raf = requestAnimationFrame(autoScroll);
  };
  const finish = (commit) => {
    if (expCatDrag !== d) return;
    expCatDrag = null;
    if (d.raf) cancelAnimationFrame(d.raf);
    grip.removeEventListener('pointermove', onMove);
    grip.removeEventListener('pointerup', onUp);
    grip.removeEventListener('pointercancel', onCancel);
    grip.removeEventListener('lostpointercapture', onCancel);
    // transition を外してから transform を戻すので、入れ替え後の位置へ動いて見えない
    list.classList.remove('dragging');
    row.classList.remove('lifted');
    for (const r of rows) r.style.transform = '';
    if (commit && d.to !== from) {
      list.insertBefore(row, d.to > from ? rows[d.to].nextSibling : rows[d.to]);
      const draft = getDraft();
      const [c] = draft.splice(from, 1);
      draft.splice(d.to, 0, c);
      grip.focus();
    }
  };
  const onUp = (ev) => {
    if (ev.pointerId !== d.pointerId) return;
    d.clientY = ev.clientY;
    update();
    finish(true);
  };
  const onCancel = (ev) => {
    if (ev.pointerId !== d.pointerId) return;
    finish(false);
  };
  grip.addEventListener('pointermove', onMove);
  grip.addEventListener('pointerup', onUp);
  grip.addEventListener('pointercancel', onCancel);
  grip.addEventListener('lostpointercapture', onCancel);
}

// m(EXPENSE / INCOME)の分類を編集するダイアログを開く
function openExpCatDialog(m) {
  catTarget = m;
  expCatTitle.textContent = m.catTitle + 'の設定';
  expCatDrag = null;
  expCatList.textContent = '';
  expCatError.textContent = '';
  expCatDraft = [];
  for (const c of m.categories) {
    addExpCatRow({ id: c.id, name: c.name, description: c.description, icon: c.icon || '', fixed: c.fixed === true });
  }
  addExpCatRow({ name: '', description: '', icon: '', fixed: false });
  expCatDialog.showModal();
}

async function saveExpenseCategories() {
  const m = catTarget;
  const body = expCatDraft
    .filter((c) => c.name.trim() !== '')
    .map((c) => {
      const o = { name: c.name.trim(), description: c.description, icon: c.icon || '', fixed: c.fixed === true };
      return c.id === undefined ? o : { id: c.id, ...o };
    });
  try {
    const res = await fetch(m.catApi, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    if (!res.ok) throw new Error(await res.text());
    m.categories = await res.json();
    updateCatColWidth();
  } catch (e) {
    expCatError.textContent = '保存に失敗しました: ' + e.message;
    return;
  }
  expCatDialog.close();
  try {
    await loadItems(m);
    statusEl.textContent = '';
  } catch (e) {
    statusEl.textContent = '読み込みに失敗しました: ' + e.message;
  }
}

document.getElementById('exp-cat-cancel').addEventListener('click', () => expCatDialog.close());
document.getElementById('exp-cat-ok').addEventListener('click', saveExpenseCategories);

// アイコン選択ダイアログ
const iconDialog = document.getElementById('icon-dialog');
const iconSearch = document.getElementById('icon-search');
const iconGrid = document.getElementById('icon-grid');
const iconPage = document.getElementById('icon-page');
const iconPrev = document.getElementById('icon-prev');
const iconNext = document.getElementById('icon-next');
const ICONS_PER_PAGE = 48;
let iconNames = null; // 同梱のアイコン名の一覧(初回に作る)
let iconPicker = { current: '', onPick: null, page: 0, list: [] };

// 読み込み済みの tabler-icons.min.css の規則(.ti-<name>:before)からアイコン名を集める。
// アイコンを更新しても一覧を手で直さずに済む
function loadIconNames() {
  if (iconNames) return iconNames;
  const set = new Set();
  for (const sheet of document.styleSheets) {
    if (!sheet.href || !sheet.href.includes('tabler-icons')) continue;
    let rules;
    try { rules = sheet.cssRules; } catch { continue; }
    for (const r of rules) {
      if (!r.selectorText) continue;
      for (const sel of r.selectorText.split(',')) {
        const m = /^\.ti-([a-z0-9-]+)::?before$/.exec(sel.trim());
        if (m) set.add(m[1]);
      }
    }
  }
  iconNames = [...set].sort();
  return iconNames;
}

function renderIconPage() {
  const { list } = iconPicker;
  const pages = Math.max(1, Math.ceil(list.length / ICONS_PER_PAGE));
  iconPicker.page = Math.min(Math.max(0, iconPicker.page), pages - 1);
  const start = iconPicker.page * ICONS_PER_PAGE;
  iconGrid.textContent = '';
  for (const name of list.slice(start, start + ICONS_PER_PAGE)) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'icon-cell' + (name === iconPicker.current ? ' selected' : '');
    b.title = name;
    b.setAttribute('aria-label', name);
    const i = document.createElement('i');
    i.className = 'ti ti-' + name;
    b.appendChild(i);
    b.addEventListener('click', () => pickIcon(name));
    iconGrid.appendChild(b);
  }
  if (list.length === 0) {
    const p = document.createElement('p');
    p.className = 'icon-empty';
    p.textContent = '該当するアイコンがありません';
    iconGrid.appendChild(p);
  }
  iconPage.textContent = `${iconPicker.page + 1} / ${pages} ページ(${list.length}件)`;
  iconPrev.disabled = iconPicker.page === 0;
  iconNext.disabled = iconPicker.page >= pages - 1;
}

// 検索語(空白区切りのすべてを含む)で絞り込み、1ページ目に戻す
function filterIcons() {
  const terms = iconSearch.value.trim().toLowerCase().split(/\s+/).filter((x) => x);
  iconPicker.list = loadIconNames().filter((n) => terms.every((w) => n.includes(w)));
  iconPicker.page = 0;
  renderIconPage();
}

// current は今のアイコン名(空はアイコンなし)。選んだら onPick(アイコン名) を呼ぶ。
// キャンセル・Esc では呼ばない
function openIconPicker(current, onPick) {
  iconPicker = { current, onPick, page: 0, list: [] };
  iconSearch.value = '';
  filterIcons();
  iconDialog.showModal();
  iconSearch.focus();
}

function pickIcon(name) {
  const f = iconPicker.onPick;
  iconPicker.onPick = null;
  iconDialog.close();
  if (f) f(name);
}

iconSearch.addEventListener('input', filterIcons);
iconPrev.addEventListener('click', () => { iconPicker.page--; renderIconPage(); });
iconNext.addEventListener('click', () => { iconPicker.page++; renderIconPage(); });
document.getElementById('icon-none').addEventListener('click', () => pickIcon(''));
document.getElementById('icon-cancel').addEventListener('click', () => iconDialog.close());

// メンバー設定ダイアログ
const memDialog = document.getElementById('mem-dialog');
const memList = document.getElementById('mem-list');
const memError = document.getElementById('mem-error');
// 編集中の一覧。id は既存のメンバーのみ持つ。
// icon は設定済みアイコンのURL、iconBlob は選んだがまだ送っていない画像(決定で送る)
let memDraft = [];

// アイコンとして送る画像の一辺(px)。中央を正方形に切り抜いて縮小する
const ICON_SIZE = 256;

// 画像ファイルを読み込み、中央を正方形に切り抜いて ICON_SIZE 以下に縮小した PNG の Blob を返す
async function makeIconBlob(file) {
  const url = URL.createObjectURL(file);
  try {
    const img = new Image();
    img.src = url;
    try {
      await img.decode();
    } catch {
      throw new Error('画像を読み込めません');
    }
    const side = Math.min(img.naturalWidth, img.naturalHeight);
    const out = Math.min(ICON_SIZE, side);
    const canvas = document.createElement('canvas');
    canvas.width = out;
    canvas.height = out;
    canvas.getContext('2d').drawImage(img,
      (img.naturalWidth - side) / 2, (img.naturalHeight - side) / 2, side, side, 0, 0, out, out);
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/png'));
    if (!blob) throw new Error('画像を変換できません');
    return blob;
  } finally {
    URL.revokeObjectURL(url);
  }
}

function addMemRow(m) {
  const row = document.createElement('li');
  row.className = 'cat-trow mem-trow';
  const grip = document.createElement('button');
  grip.type = 'button';
  grip.className = 'cat-grip ti ti-grip-vertical';
  const gripSlot = document.createElement('span');
  gripSlot.className = 'grip-slot';
  const iconSlot = document.createElement('span');
  iconSlot.className = 'icon-slot';
  // アイコン。押すとファイルを選び、選んだ画像を丸く表示する(送るのは決定のとき)
  const iconBtn = document.createElement('button');
  iconBtn.type = 'button';
  iconBtn.className = 'mem-icon-btn';
  const file = document.createElement('input');
  file.type = 'file';
  file.accept = 'image/png,image/jpeg,image/gif,image/webp';
  file.hidden = true;
  let previewUrl = null;
  const renderIcon = () => {
    iconBtn.textContent = '';
    const src = previewUrl || m.icon;
    if (src) {
      const img = document.createElement('img');
      img.className = 'mem-icon';
      img.src = src;
      img.alt = '';
      iconBtn.appendChild(img);
      iconBtn.title = 'アイコンを変更';
    } else {
      const i = document.createElement('i');
      i.className = 'ti ti-photo-plus';
      iconBtn.appendChild(i);
      iconBtn.title = 'アイコンを設定';
    }
  };
  renderIcon();
  iconBtn.addEventListener('click', () => file.click());
  file.addEventListener('change', async () => {
    const f = file.files[0];
    file.value = '';
    if (!f) return;
    try {
      m.iconBlob = await makeIconBlob(f);
    } catch (e) {
      memError.textContent = 'アイコンを設定できません: ' + e.message;
      return;
    }
    memError.textContent = '';
    if (previewUrl) URL.revokeObjectURL(previewUrl);
    previewUrl = URL.createObjectURL(m.iconBlob);
    renderIcon();
  });
  const name = document.createElement('input');
  name.type = 'text';
  name.placeholder = 'メンバー名';
  name.value = m.name;
  const del = document.createElement('button');
  del.type = 'button';
  del.className = 'ti ti-trash';
  del.title = '削除';
  const delSlot = document.createElement('span');
  delSlot.className = 'del-slot';
  const setGripLabel = () => {
    const label = '「' + name.value + '」を動かす';
    grip.title = label;
    grip.setAttribute('aria-label', label);
  };
  setGripLabel();
  let active = !(m.id === undefined && m.name === '');
  if (active) {
    gripSlot.appendChild(grip);
    delSlot.appendChild(del);
  }
  // 末尾の空行はアイコンを設定できない(名前を入れると設定できる)
  iconBtn.disabled = !active;
  iconSlot.append(iconBtn, file);
  row.append(gripSlot, iconSlot, name, delSlot);
  memList.appendChild(row);
  memDraft.push(m);

  row.addEventListener('input', () => {
    m.name = name.value;
    setGripLabel();
    if (!active) {
      active = true;
      gripSlot.appendChild(grip);
      delSlot.appendChild(del);
      iconBtn.disabled = false;
      addMemRow({ name: '' });
    }
  });
  del.addEventListener('click', () => {
    row.remove();
    memDraft.splice(memDraft.indexOf(m), 1);
  });
  bindRowMove(row, grip, memList, () => memDraft);
}

function openMemDialog() {
  memList.textContent = '';
  memError.textContent = '';
  memDraft = [];
  for (const m of members) addMemRow({ id: m.id, name: m.name, icon: m.icon });
  addMemRow({ name: '' });
  memDialog.showModal();
}

async function saveMembers() {
  const rows = memDraft.filter((m) => m.name.trim() !== '');
  const body = rows.map((m) => (m.id === undefined ? { name: m.name.trim() } : { id: m.id, name: m.name.trim() }));
  let saved = false;
  try {
    const res = await fetch('/api/members', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    if (!res.ok) throw new Error(await res.text());
    members = await res.json();
    saved = true;
    // 返る一覧は送った順。新規の行にも採番された id を持たせ、やり直しても二重に追加しないようにする
    rows.forEach((m, i) => { m.id = members[i].id; });
    // 選んだアイコンは、id が決まってから送る
    for (const m of rows) {
      if (!m.iconBlob) continue;
      const r = await fetch('/api/members/' + m.id + '/icon', {
        method: 'PUT',
        headers: { 'Content-Type': m.iconBlob.type },
        body: m.iconBlob,
      });
      if (!r.ok) throw new Error(m.name.trim() + ' のアイコン: ' + await r.text());
      const updated = await r.json();
      m.iconBlob = null;
      m.icon = updated.icon;
      const i = members.findIndex((x) => x.id === updated.id);
      if (i >= 0) members[i] = updated;
    }
  } catch (e) {
    memError.textContent = '保存に失敗しました: ' + e.message;
    // 一覧の置き換えまで済んでいれば、表はその内容で描き直す
    if (saved) renderRows();
    return;
  }
  memDialog.close();
  try {
    await loadItems(mode);
    statusEl.textContent = '';
  } catch (e) {
    statusEl.textContent = '読み込みに失敗しました: ' + e.message;
  }
}

document.getElementById('mem-cancel').addEventListener('click', () => memDialog.close());
document.getElementById('mem-ok').addEventListener('click', saveMembers);

load();

// TSVインポート
const importDialog = document.getElementById('import-dialog');
const importText = document.getElementById('import-text');
const importError = document.getElementById('import-error');

// TSVを取引の配列に直す。失敗なら { errors } を返す
function parseImport(text) {
  const errors = [];
  const list = [];
  if (members.length < 2) return { errors: ['メンバーが2人未満です(メンバーの設定で2人以上登録してください)'] };
  const [m1, m2] = [members[0].id, members[1].id];
  const lines = text.split('\n');
  lines.forEach((raw, i) => {
    const line = raw.replace(/\r$/, '');
    if (line.trim() === '') return;
    const c = line.split('\t');
    const col = (n) => (c[n] === undefined ? '' : c[n]).trim();
    const fail = (msg) => errors.push((i + 1) + '行目: ' + msg);
    let ok = true;
    const bad = (msg) => { ok = false; fail(msg); };

    let date = '';
    if (col(0) !== '') {
      date = parseDate(col(0));
      if (date === null) { date = ''; bad('日付を解釈できません: ' + col(0)); }
    }
    const category = col(3);
    if (category !== '' && !EXPENSE.categories.some((x) => x.name === category)) bad('未定義の分類です: ' + category);
    const intOf = (s) => {
      const v = s.replace(/[\u00A5\uFFE5\\,\uFF0C\s]/g, '');
      return /^-?\d+$/.test(v) ? Number(v) : null;
    };
    let unitPrice = 0;
    if (col(4) !== '') {
      unitPrice = intOf(col(4));
      if (unitPrice === null) { unitPrice = 0; bad('単価を解釈できません: ' + col(4)); }
    }
    let quantity = 1;
    if (col(5) !== '') {
      quantity = intOf(col(5));
      if (quantity === null) { quantity = 1; bad('件数を解釈できません: ' + col(5)); }
    }
    const ratio = (n, label) => {
      const s = col(n);
      if (s === '') return 0;
      if (!/^-?\d+$/.test(s)) { bad(label + 'を解釈できません: ' + s); return 0; }
      return Number(s);
    };
    const payer = [];
    const p1 = ratio(7, 'メンバー1立替比率');
    const p2 = ratio(8, 'メンバー2立替比率');
    if (p1 !== 0) payer.push({ memberId: m1, weight: p1 });
    if (p2 !== 0) payer.push({ memberId: m2, weight: p2 });
    const burden = [];
    const b0 = ratio(9, '家計負担比率');
    const b1 = ratio(10, 'メンバー1負担比率');
    const b2 = ratio(11, 'メンバー2負担比率');
    if (b0 !== 0) burden.push({ memberId: 0, weight: b0 });
    if (b1 !== 0) burden.push({ memberId: m1, weight: b1 });
    if (b2 !== 0) burden.push({ memberId: m2, weight: b2 });
    if (ok && burden.length === 0) bad('負担比率がすべて空です');
    if (!ok) return;
    list.push({
      date, payee: col(1), purpose: col(2), unitPrice, taxRate: 0, quantity,
      note: col(12), category, payer, burden, accountMonth: viewMonth,
    });
  });
  if (errors.length === 0 && list.length === 0) errors.push('取り込む行がありません');
  return { errors, list };
}

async function runImport() {
  importError.textContent = '';
  if (isLocked()) {
    importError.textContent = '表示中の月は確定済みのため取り込めません';
    return;
  }
  const { errors, list } = parseImport(importText.value);
  if (errors.length > 0) {
    importError.textContent = errors.join('\n');
    return;
  }
  try {
    const res = await fetch('/api/transactions/import', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(list),
    });
    if (!res.ok) throw new Error(await res.text());
    const created = await res.json();
    for (const t of created) {
      transactions.push(EXPENSE.normalize(t));
      for (const k of suggestKeys) addSuggestion(k, t[k]);
    }
  } catch (e) {
    importError.textContent = 'インポートに失敗しました: ' + e.message;
    return;
  }
  importDialog.close();
  renderRows();
  scrollToBottom();
}

function openImportDialog() {
  importText.value = '';
  importError.textContent = '';
  importDialog.showModal();
  importText.focus();
}
document.getElementById('import-cancel').addEventListener('click', () => importDialog.close());
document.getElementById('import-ok').addEventListener('click', runImport);

// 分類インポート。開いたときに引数で渡されたリストの分類(支出の分類・収入の分類)に追加する
const expCatImportDialog = document.getElementById('exp-cat-import-dialog');
const expCatImportTitle = document.getElementById('exp-cat-import-title');
const expCatImportText = document.getElementById('exp-cat-import-text');
const expCatImportError = document.getElementById('exp-cat-import-error');
let catImportTarget = EXPENSE;

async function runExpCatImport() {
  const m = catImportTarget;
  expCatImportError.textContent = '';
  const seen = new Set(m.categories.map((c) => c.name));
  const added = [];
  for (const line of expCatImportText.value.split('\n')) {
    const name = line.trim();
    if (name === '' || seen.has(name)) continue;
    seen.add(name);
    added.push({ name, description: '' });
  }
  if (added.length === 0) {
    expCatImportError.textContent = '追加する分類がありません';
    return;
  }
  const body = m.categories
    .map((c) => ({ id: c.id, name: c.name, description: c.description, fixed: c.fixed === true }))
    .concat(added);
  try {
    const res = await fetch(m.catApi, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    if (!res.ok) throw new Error(await res.text());
    m.categories = await res.json();
    updateCatColWidth();
  } catch (e) {
    expCatImportError.textContent = 'インポートに失敗しました: ' + e.message;
    return;
  }
  expCatImportDialog.close();
  try {
    await loadItems(m);
    statusEl.textContent = '';
  } catch (e) {
    statusEl.textContent = '読み込みに失敗しました: ' + e.message;
  }
}

function openExpCatImport(m) {
  catImportTarget = m;
  expCatImportTitle.textContent = m.catTitle + 'のインポート';
  expCatImportText.value = '';
  expCatImportError.textContent = '';
  expCatImportDialog.showModal();
  expCatImportText.focus();
}
document.getElementById('exp-cat-import-cancel').addEventListener('click', () => expCatImportDialog.close());
document.getElementById('exp-cat-import-ok').addEventListener('click', runExpCatImport);

// 設定メニュー(月選択行の右端)。項目の並びは収入と支出で同じ
const settingsWrap = document.getElementById('settings-wrap');
const settingsOpen = document.getElementById('settings-open');
let settingsMenu = null;

function closeSettingsMenu() {
  if (!settingsMenu) return;
  settingsMenu.remove();
  settingsMenu = null;
  settingsOpen.setAttribute('aria-expanded', 'false');
}

function toggleSettingsMenu() {
  if (settingsMenu) { closeSettingsMenu(); return; }
  const entries = [
    ['メンバー設定', () => openMemDialog()],
    ['収入分類設定', () => openExpCatDialog(INCOME)],
    ['支出分類設定', () => openExpCatDialog(EXPENSE)],
    null,
    ['収入分類インポート', () => openExpCatImport(INCOME)],
    ['支出分類インポート', () => openExpCatImport(EXPENSE)],
    ['支出リストインポート', () => openImportDialog()],
  ];
  settingsMenu = document.createElement('div');
  settingsMenu.className = 'cat-menu settings-menu';
  settingsMenu.setAttribute('role', 'menu');
  for (const e of entries) {
    if (!e) {
      const hr = document.createElement('div');
      hr.className = 'settings-sep';
      settingsMenu.appendChild(hr);
      continue;
    }
    const el = document.createElement('div');
    el.className = 'cat-item';
    el.setAttribute('role', 'menuitem');
    const n = document.createElement('span');
    n.className = 'cat-item-name';
    n.textContent = e[0];
    el.appendChild(n);
    el.addEventListener('click', () => { closeSettingsMenu(); e[1](); });
    settingsMenu.appendChild(el);
  }
  settingsWrap.appendChild(settingsMenu);
  settingsOpen.setAttribute('aria-expanded', 'true');
}

settingsOpen.addEventListener('click', toggleSettingsMenu);
document.addEventListener('mousedown', (e) => {
  if (settingsMenu && !settingsWrap.contains(e.target)) closeSettingsMenu();
});
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && settingsMenu) closeSettingsMenu();
});

// レシート取り込み
const receiptDialog = document.getElementById('receipt-dialog');
const receiptFile = document.getElementById('receipt-file');
const receiptListEl = document.getElementById('receipt-list');
const receiptOpen = document.getElementById('receipt-open');
const receiptBadge = document.getElementById('receipt-badge');
const receiptReview = document.getElementById('receipt-review');
const receiptImage = document.getElementById('receipt-image');
const receiptView = document.getElementById('receipt-view');
const receiptError = document.getElementById('receipt-error');
const receiptOk = document.getElementById('receipt-ok');
const receiptPollMs = 3000;
const receiptStatusText = { waiting: '待機中', reading: '解析中', done: '確認待ち', failed: '失敗' };
let receiptJobs = []; // サーバーにある取り込み中のレシート
let receiptShown = ''; // 一覧に描いた receiptJobs(変わったときだけ描き直す)
let receiptTimer = 0;
let receiptCur = null; // 確認中のレシート(編集中の内容)

function newReceiptRow(it) {
  const r = {
    purpose: (it && it.purpose) || '',
    unitPrice: (it && it.unitPrice) || 0, quantity: (it && it.quantity) || 1,
  };
  return r;
}

function renderReceipt() {
  receiptView.textContent = '';
  const rc = receiptCur;
  if (!rc) return;

  const mkInput = (type, value, cls, onInput, label) => {
    const el = document.createElement('input');
    el.type = type;
    el.value = value;
    if (cls) el.className = cls;
    el.setAttribute('aria-label', label);
    el.addEventListener('input', () => onInput(el.value));
    return el;
  };

  const head = document.createElement('div');
  head.className = 'rc-head';
  const lbl = (text, el) => {
    const l = document.createElement('label');
    l.append(text, el);
    return l;
  };
  const dateBox = document.createElement('div');
  dateBox.className = 'rc-date';
  const dateTd = document.createElement('div');
  buildDateCell(dateTd, () => rc.date, (v) => { rc.date = v; });
  dateBox.appendChild(dateTd);
  head.appendChild(lbl('日付', dateBox));
  head.appendChild(lbl('支出先', mkInput('text', rc.payee, '', (v) => { rc.payee = v; }, '支出先')));
  for (const key of ['payer', 'burden']) {
    const box = document.createElement('div');
    box.className = 'rc-weight';
    const inner = document.createElement('div');
    box.appendChild(inner);
    buildWeightCell(inner, rc, key, () => {});
    head.appendChild(lbl(key === 'payer' ? '立替' : '負担', box));
  }
  const totalEl = document.createElement('div');
  totalEl.className = 'rc-total';
  const showTotal = () => {
    const sum = rc.items.reduce((a, it) => a + it.unitPrice * it.quantity, 0);
    totalEl.textContent = '総額 ¥' + sum.toLocaleString('ja-JP');
    if (rc.total !== undefined && rc.total !== sum) {
      const warn = document.createElement('span');
      warn.className = 'rc-mismatch';
      warn.textContent = 'レシートの合計 ¥' + rc.total.toLocaleString('ja-JP');
      totalEl.prepend(warn);
    }
  };
  showTotal();
  head.appendChild(totalEl);
  receiptView.appendChild(head);

  // 見出しは明細のスクロール領域の外の別の表に置き、列幅は同じ colgroup でそろえる
  const box = document.createElement('div');
  box.className = 'rc-table-box';
  const headWrap = document.createElement('div');
  headWrap.className = 'thead-wrap';
  const wrap = document.createElement('div');
  wrap.className = 'rc-scroll';
  const mkTable = () => {
    const t = document.createElement('table');
    t.className = 'rc-table';
    const cg = document.createElement('colgroup');
    for (const c of ['', 'col-money', 'rc-col-qty', 'col-del']) {
      const col = document.createElement('col');
      if (c) col.className = c;
      cg.appendChild(col);
    }
    t.appendChild(cg);
    return t;
  };
  const headTable = mkTable();
  const table = mkTable();
  const hr = headTable.createTHead().insertRow();
  for (const h of ['内容', '単価', '件数', '']) {
    const th = document.createElement('th');
    th.textContent = h;
    hr.appendChild(th);
  }
  const tb = table.createTBody();
  // 末尾には常に空行を1行出す。入力すると行(rc.items)に加わり、その下にまた空行が出る
  const addRow = (it, committed) => {
    const tr = tb.insertRow();
    const td1 = tr.insertCell();
    const tdP = tr.insertCell();
    tdP.className = 'num';
    const tdQ = tr.insertCell();
    tdQ.className = 'num';
    const tdD = tr.insertCell();
    tdD.className = 'del';
    const del = document.createElement('button');
    del.type = 'button';
    del.className = 'ti ti-trash';
    del.title = '行を削除';
    del.hidden = !committed;
    del.addEventListener('click', () => {
      const idx = rc.items.indexOf(it);
      if (idx < 0) return;
      rc.items.splice(idx, 1);
      tr.remove();
      showTotal();
    });
    tdD.appendChild(del);
    let showQ = () => {};
    const commit = () => {
      if (committed) return;
      committed = true;
      rc.items.push(it);
      del.hidden = false;
      addRow(newReceiptRow(), false);
      showQ();
    };
    const intOf = (v) => { const n = Math.trunc(Number(v)); return Number.isFinite(n) ? n : 0; };
    const purpose = mkInput('text', it.purpose, '', (v) => { it.purpose = v; commit(); showTotal(); }, '内容');
    td1.appendChild(purpose);

    // 数値欄: 編集していないときは記号付き、フォーカス中は数字だけ
    const numInput = (key, label, text) => {
      const input = document.createElement('input');
      input.type = 'text';
      input.inputMode = 'numeric';
      input.setAttribute('aria-label', label);
      const show = () => { input.value = text(false); };
      input.addEventListener('focus', () => {
        input.value = text(true);
        input.select();
      });
      input.addEventListener('blur', show);
      input.addEventListener('input', () => {
        const neg = key === 'unitPrice' && input.value.trim().startsWith('-');
        const digits = (neg ? '-' : '') + input.value.replace(/[^0-9]/g, '');
        if (digits !== input.value) input.value = digits;
        it[key] = intOf(digits);
        commit();
        showTotal();
      });
      show();
      return { input, show };
    };
    const price = numInput('unitPrice', '単価', (focus) => (it.unitPrice === 0 ? '' : focus ? String(it.unitPrice) : formatYen(it.unitPrice)));
    const qty = numInput('quantity', '件数', (focus) => (!committed ? '' : focus ? String(it.quantity) : 'x ' + it.quantity));
    showQ = qty.show;
    tdP.appendChild(price.input);
    tdQ.appendChild(qty.input);
  };
  for (const it of rc.items) addRow(it, true);
  addRow(newReceiptRow(), false);
  headWrap.appendChild(headTable);
  wrap.appendChild(table);
  box.append(headWrap, wrap);
  receiptView.appendChild(box);
  linkHeader(headWrap, wrap);
}

async function receiptFetch(path, opt) {
  const res = await fetch('/api/receipts' + path, opt);
  if (!res.ok) {
    const err = new Error((await res.text()).trim());
    err.status = res.status;
    throw err;
  }
  return res;
}

// loadReceipts は一覧を取り直す。読み取りが残っている間は、間を空けて繰り返す。
async function loadReceipts() {
  clearTimeout(receiptTimer);
  try {
    receiptJobs = await (await receiptFetch('')).json();
    renderReceiptList();
  } finally {
    clearTimeout(receiptTimer);
    if (receiptJobs.some((j) => j.status === 'waiting' || j.status === 'reading')) {
      receiptTimer = setTimeout(() => loadReceipts().catch(() => {}), receiptPollMs);
    }
  }
}

function renderReceiptList() {
  const done = receiptJobs.filter((j) => j.status === 'done').length;
  receiptBadge.textContent = done;
  receiptBadge.hidden = done === 0;
  receiptOpen.classList.toggle('busy', receiptJobs.some((j) => j.status === 'waiting' || j.status === 'reading'));
  const key = JSON.stringify(receiptJobs);
  if (key === receiptShown) return;
  receiptShown = key;
  receiptListEl.textContent = '';
  for (const job of receiptJobs) {
    const li = document.createElement('li');
    const open = document.createElement('button');
    open.type = 'button';
    open.className = 'rc-open';
    open.disabled = job.status !== 'done';
    open.addEventListener('click', () => openReceipt(job));
    const img = document.createElement('img');
    img.src = '/api/receipts/' + job.id + '/image';
    img.alt = '';
    const status = document.createElement('span');
    status.className = 'rc-status ' + job.status;
    status.textContent = receiptStatusText[job.status];
    const summary = document.createElement('span');
    summary.className = 'rc-summary ' + job.status;
    summary.textContent = job.receipt ? [job.receipt.date, job.receipt.payee].filter(Boolean).join(' ') : job.error || '';
    open.append(img, status, summary);
    li.appendChild(open);
    const action = (icon, title, path, method) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'hdr-btn ti ' + icon;
      btn.title = title;
      btn.addEventListener('click', () => runReceiptAction(btn, path, method));
      li.appendChild(btn);
    };
    if (job.status === 'failed') action('ti-refresh', '再試行', '/' + job.id + '/retry', 'POST');
    action('ti-trash', '削除', '/' + job.id, 'DELETE');
    receiptListEl.appendChild(li);
  }
}

async function runReceiptAction(btn, path, method) {
  btn.disabled = true;
  receiptError.textContent = '';
  try {
    await receiptFetch(path, { method });
  } catch (e) {
    // 404 は別の画面で消した後なので、一覧を取り直すだけでよい
    if (e.status !== 404) receiptError.textContent = '操作に失敗しました: ' + e.message;
  }
  btn.disabled = false;
  await refreshReceipts();
}

// refreshReceipts は一覧を取り直し、失敗をダイアログに出す。
async function refreshReceipts() {
  try {
    await loadReceipts();
  } catch (e) {
    receiptError.textContent = '一覧を取得できません: ' + e.message;
  }
}

function showReceiptReview(on) {
  receiptDialog.classList.toggle('review', on);
  receiptReview.hidden = !on;
  receiptListEl.hidden = on;
  document.getElementById('receipt-review-buttons').hidden = !on;
  document.getElementById('receipt-list-buttons').hidden = on;
  if (!on) receiptCur = null;
}

let receiptOpenJob = null; // 開いたときの job(リセット用)

// buildReceiptCur は読み取り結果から編集用の状態を組み立てる。
function buildReceiptCur(job) {
  const r = job.receipt;
  return {
    id: job.id, date: r.date, payee: r.payee, total: r.total,
    payer: [], burden: defaultBurden(),
    items: r.items.map(newReceiptRow),
  };
}

function resetReceipt() {
  if (!receiptOpenJob) return;
  receiptCur = buildReceiptCur(receiptOpenJob);
  receiptError.textContent = '';
  receiptOk.disabled = false;
  renderReceipt();
}

function receiptTsv() {
  const rc = receiptCur;
  const cell = (v) => String(v).replace(/[\t\r\n]+/g, ' ');
  return rc.items.filter((it) => it.purpose.trim() !== '' || it.unitPrice !== 0)
    .map((it) => [rc.date, rc.payee, it.purpose, it.unitPrice, it.quantity].map(cell).join('\t'))
    .join('\n');
}

// container には呼び出し元の開いている <dialog> を渡す。モーダル表示中は
// ダイアログの外が inert になり、body に足した textarea は選択できないため。
async function copyText(text, container = document.body) {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch (e) {
      // 権限などで拒否されたときは下の代替処理を試す
    }
  }
  const prev = document.activeElement;
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.top = '0';
  ta.style.left = '0';
  ta.style.opacity = '0';
  container.appendChild(ta);
  let ok = false;
  try {
    ta.focus();
    ta.select();
    ta.setSelectionRange(0, text.length);
    ok = document.execCommand('copy');
  } finally {
    ta.remove();
    if (prev && typeof prev.focus === 'function') prev.focus();
  }
  if (!ok) throw new Error('クリップボードに書き込めませんでした');
}

let receiptCopyTimer = 0;
async function copyReceipt() {
  receiptError.textContent = '';
  const btn = document.getElementById('receipt-copy');
  const text = receiptTsv();
  if (text === '') {
    receiptError.textContent = 'コピーする行がありません';
    return;
  }
  try {
    await copyText(text, btn.closest('dialog') || document.body);
  } catch (e) {
    receiptError.textContent = 'コピーに失敗しました: ' + e.message;
    return;
  }
  btn.textContent = 'コピーしました';
  clearTimeout(receiptCopyTimer);
  receiptCopyTimer = setTimeout(() => { btn.textContent = 'コピー'; }, 1500);
}

function openReceipt(job) {
  receiptOpenJob = job;
  receiptCur = buildReceiptCur(job);
  receiptError.textContent = '';
  receiptOk.disabled = false;
  receiptImage.classList.remove('zoom');
  receiptImage.querySelector('img').src = '/api/receipts/' + job.id + '/image';
  showReceiptReview(true);
  receiptImage.scrollTo(0, 0);
  renderReceipt();
}

async function addReceiptFiles(files) {
  const add = document.getElementById('receipt-add');
  add.disabled = true;
  receiptError.textContent = '';
  const errors = [];
  for (const file of files) {
    try {
      await receiptFetch('', { method: 'POST', body: file });
    } catch (e) {
      errors.push(file.name + ': ' + e.message);
    }
    await refreshReceipts();
  }
  if (errors.length > 0) receiptError.textContent = '追加に失敗しました: ' + errors.join(' / ');
  add.disabled = false;
}

async function runReceiptImport() {
  receiptError.textContent = '';
  if (isLocked()) {
    receiptError.textContent = '表示中の月は確定済みのため反映できません';
    return;
  }
  const rc = receiptCur;
  const list = rc.items.filter((it) => it.purpose.trim() !== '' || it.unitPrice !== 0).map((it) => ({
    date: rc.date, payee: rc.payee, purpose: it.purpose, unitPrice: it.unitPrice, taxRate: 0,
    quantity: it.quantity, note: '', category: guessCategory({ purpose: it.purpose }, EXPENSE),
    payer: rc.payer, burden: rc.burden, accountMonth: viewMonth,
  }));
  if (list.length === 0) {
    receiptError.textContent = '反映する行がありません';
    return;
  }
  receiptOk.disabled = true;
  try {
    const res = await fetch('/api/transactions/import', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(list),
    });
    if (!res.ok) throw new Error(await res.text());
    const created = await res.json();
    for (const t of created) {
      transactions.push(EXPENSE.normalize(t));
      for (const k of suggestKeys) addSuggestion(k, t[k]);
    }
  } catch (e) {
    receiptError.textContent = '反映に失敗しました: ' + e.message;
    receiptOk.disabled = false;
    return;
  }
  renderRows();
  scrollToBottom();
  showReceiptReview(false);
  try {
    await receiptFetch('/' + rc.id, { method: 'DELETE' });
  } catch (e) {
    if (e.status !== 404) receiptError.textContent = '取引には反映しましたが、レシートを一覧から消せませんでした: ' + e.message;
  }
  await refreshReceipts();
  if (receiptJobs.length === 0 && receiptError.textContent === '') receiptDialog.close();
}

document.getElementById('receipt-open').addEventListener('click', () => {
  receiptError.textContent = '';
  showReceiptReview(false);
  receiptDialog.showModal();
  refreshReceipts();
});
document.getElementById('receipt-add').addEventListener('click', () => {
  receiptFile.value = '';
  receiptFile.click();
});
receiptFile.addEventListener('change', () => addReceiptFiles([...receiptFile.files]));
receiptImage.addEventListener('click', () => receiptImage.classList.toggle('zoom'));
document.getElementById('receipt-close').addEventListener('click', () => receiptDialog.close());
document.getElementById('receipt-back').addEventListener('click', () => {
  receiptError.textContent = '';
  showReceiptReview(false);
});
document.getElementById('receipt-reset').addEventListener('click', resetReceipt);
document.getElementById('receipt-copy').addEventListener('click', copyReceipt);
receiptOk.addEventListener('click', runReceiptImport);
loadReceipts().catch(() => {}); // 確認待ちの件数を出す。読み取りが未設定なら何も出さない

// 全ダイアログ共通: 背景(backdrop)のクリックで閉じる。キャンセルボタンと同じく close() のみ行う。
// 押下と解放の両方がダイアログの矩形の外のときだけ閉じる(中からのドラッグ終了では閉じない)。
function closeOnBackdropClick(dialog) {
  const outside = (e) => {
    const r = dialog.getBoundingClientRect();
    return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
  };
  let downOutside = false;
  dialog.addEventListener('pointerdown', (e) => { downOutside = outside(e); });
  dialog.addEventListener('click', (e) => {
    if (downOutside && e.target === dialog && outside(e)) dialog.close();
    downOutside = false;
  });
}
document.querySelectorAll('dialog').forEach(closeOnBackdropClick);
