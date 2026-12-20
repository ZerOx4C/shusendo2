// 取引リスト画面
'use strict';

const rowsEl = document.getElementById('rows');
const blankEl = document.getElementById('blank');
const scroller = document.getElementById('scroller');
const statusEl = document.getElementById('status');

// 列定義(総額は計算で求めるため含めない)
const fields = [
  { key: 'date', type: 'date' },
  { key: 'payee', type: 'text' },
  { key: 'purpose', type: 'text' },
  { key: 'unitPrice', type: 'number' },
  { key: 'taxRate', type: 'number' }, // 消費税率(%)。総額の計算には使わない
  { key: 'quantity', type: 'number' },
  { key: 'note', type: 'text' },
];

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

function addRow(t) {
  if (t.taxRate === undefined) t.taxRate = 0;
  const tr = document.createElement('tr');
  const totalTd = document.createElement('td');
  totalTd.className = 'total';
  const updateTotal = () => { totalTd.textContent = formatTotal(t); };

  const save = async () => {
    try {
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
    input.type = f.type;
    if (f.type === 'number') {
      td.className = 'num';
      input.min = '0';
      input.step = '1';
      input.inputMode = 'numeric';
    }
    input.value = f.type === 'number' && t[f.key] === 0 ? '' : t[f.key];
    input.addEventListener('input', () => {
      t[f.key] = f.type === 'number' ? (parseInt(input.value, 10) || 0) : input.value;
      updateTotal();
    });
    input.addEventListener('change', save);
    td.appendChild(input);
    tr.appendChild(td);
  }
  updateTotal();
  rowsEl.insertBefore(tr, blankEl);
}

function scrollToBottom() {
  scroller.scrollTop = scroller.scrollHeight;
}

async function load() {
  try {
    const res = await fetch('/api/transactions');
    if (!res.ok) throw new Error(await res.text());
    for (const t of await res.json()) addRow(t);
    scrollToBottom();
  } catch (e) {
    statusEl.textContent = '読み込みに失敗しました: ' + e.message;
  }
}

blankEl.addEventListener('click', async () => {
  try {
    const res = await fetch('/api/transactions', { method: 'POST' });
    if (!res.ok) throw new Error(await res.text());
    addRow(await res.json());
    statusEl.textContent = '';
    scrollToBottom();
  } catch (e) {
    statusEl.textContent = '追加に失敗しました: ' + e.message;
  }
});

load();
