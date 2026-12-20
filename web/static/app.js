// 取引リスト画面
'use strict';

const rowsEl = document.getElementById('rows');
const scroller = document.getElementById('scroller');
const statusEl = document.getElementById('status');

// 列定義(総額は計算で求めるため含めない)
const fields = [
  { key: 'date', type: 'date' },
  { key: 'payee', type: 'text' },
  { key: 'purpose', type: 'text' },
  { key: 'unitPrice', type: 'number', fmt: (n) => '¥' + n.toLocaleString('en-US') },
  { key: 'taxRate', type: 'number', fmt: (n) => n + '%' }, // 消費税率(%)。総額の計算には使わない
  { key: 'quantity', type: 'number', fmt: (n) => 'x ' + n },
  { key: 'note', type: 'text' },
];

// 入力候補(取引先・用途)。列ごとに datalist を用意し、値を追加すると反映する
const suggestKeys = ['payee', 'purpose'];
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

function formatTotal(t) {
  return (t.unitPrice * t.quantity).toLocaleString('ja-JP');
}

function newBlank() {
  return { date: '', payee: '', purpose: '', unitPrice: 0, taxRate: 0, quantity: 0, note: '' };
}

function isEmpty(t) {
  return t.date === '' && t.payee === '' && t.purpose === '' && t.note === '' &&
    t.unitPrice === 0 && t.taxRate === 0 && t.quantity === 0;
}

// 行を追加する。t.id が無ければ入力前の空行で、入力を始めた時点でサーバーに作成する
function addRow(t) {
  if (t.taxRate === undefined) t.taxRate = 0;
  const tr = document.createElement('tr');
  let creating = t.id === undefined ? null : Promise.resolve();
  const delTd = document.createElement('td');
  delTd.className = 'del';
  const delBtn = document.createElement('button');
  delBtn.type = 'button';
  delBtn.className = 'ti ti-trash';
  delBtn.title = '削除';
  if (t.id !== undefined) delTd.appendChild(delBtn);

  const showStatus = (msg) => { statusEl.textContent = msg; };

  const create = () => {
    creating = (async () => {
      try {
        const res = await fetch('/api/transactions', { method: 'POST' });
        if (!res.ok) throw new Error(await res.text());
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

  // 空行に入力が始まったら通常の行にして、下に新しい空行を出す
  const activate = () => {
    if (creating) return;
    create().catch(() => {});
    delTd.appendChild(delBtn);
    addRow(newBlank());
    scrollToBottom();
  };

  const remove = async () => {
    try {
      if (creating) await creating;
      if (t.id !== undefined) {
        const res = await fetch('/api/transactions/' + t.id, { method: 'DELETE' });
        if (!res.ok) throw new Error(await res.text());
      }
      tr.remove();
      showStatus('');
    } catch (e) {
      showStatus('削除に失敗しました: ' + e.message);
    }
  };
  delBtn.addEventListener('click', remove);

  tr.addEventListener('input', activate);
  tr.addEventListener('focusout', (ev) => {
    if (ev.relatedTarget && tr.contains(ev.relatedTarget)) return;
    // 作成済みで中身が空に戻った行は消す(未入力の末尾の空行は残す)
    if (creating && isEmpty(t)) remove();
  });

  const totalTd = document.createElement('td');
  totalTd.className = 'total';
  const updateTotal = () => { totalTd.textContent = formatTotal(t); };

  const save = async () => {
    try {
      if (!creating) await create();
      await creating;
      const res = await fetch('/api/transactions/' + t.id, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(t),
      });
      if (!res.ok) throw new Error(await res.text());
      statusEl.textContent = '';
    } catch (e) {
      statusEl.textContent = '保存に失敗しました: ' + e.message;
    }
  };

  for (const f of fields) {
    if (f.key === 'note') {
      tr.appendChild(totalTd);
    }
    const td = document.createElement('td');
    if (f.type === 'date') {
      td.className = 'date';
      const input = document.createElement('input');
      input.type = 'text';
      input.value = t.date;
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
        picker.value = t.date;
        if (picker.showPicker) picker.showPicker();
      });
      picker.addEventListener('change', () => {
        if (!picker.value) return;
        t.date = picker.value;
        input.value = t.date;
        activate();
        save();
      });
      input.addEventListener('change', () => {
        const v = input.value.trim() === '' ? '' : parseDate(input.value);
        if (v === null) {
          input.value = t.date;
          return;
        }
        input.value = v;
        t.date = v;
        save();
      });
      td.append(btn, input, picker);
      tr.appendChild(td);
      continue;
    }
    const input = document.createElement('input');
    const isNum = f.type === 'number';
    input.type = 'text';
    const show = () => { input.value = t[f.key] === 0 ? '' : f.fmt(t[f.key]); };
    if (isNum) {
      td.className = 'num';
      input.inputMode = 'numeric';
      show();
      input.addEventListener('focus', () => {
        input.value = t[f.key] === 0 ? '' : String(t[f.key]);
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
        const n = Math.max(0, t.quantity + (e.key === 'ArrowUp' ? 1 : -1));
        input.value = n === 0 ? '' : String(n);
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
      if (isNum) {
        const digits = input.value.replace(/[^0-9]/g, '');
        if (digits !== input.value) input.value = digits;
        t[f.key] = parseInt(digits, 10) || 0;
      } else {
        t[f.key] = input.value;
      }
      updateTotal();
    });
    input.addEventListener('change', save);
    td.appendChild(input);
    tr.appendChild(td);
  }
  tr.appendChild(delTd);
  updateTotal();
  rowsEl.appendChild(tr);
}

function scrollToBottom() {
  scroller.scrollTop = scroller.scrollHeight;
}

async function load() {
  try {
    const res = await fetch('/api/transactions');
    if (!res.ok) throw new Error(await res.text());
    for (const t of await res.json()) addRow(t);
    addRow(newBlank());
    scrollToBottom();
  } catch (e) {
    statusEl.textContent = '読み込みに失敗しました: ' + e.message;
  }
}

load();
