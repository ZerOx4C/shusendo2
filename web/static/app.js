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
  { key: 'quantity', type: 'number' },
  { key: 'note', type: 'text' },
];

function formatTotal(t) {
  return (t.unitPrice * t.quantity).toLocaleString('ja-JP');
}

function addRow(t) {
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
