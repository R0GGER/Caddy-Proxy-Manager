(function () {
  'use strict';

  const csrf = document.querySelector('meta[name="csrf-token"]')?.content || '';
  const modalEl = document.getElementById('app-modal');

  let messages = {};
  try {
    messages = JSON.parse(document.getElementById('i18n')?.textContent || '{}');
  } catch (_) { /* fall back to keys */ }

  // t returns the translated message for key with {0}, {1}, ... filled in.
  function t(key, ...args) {
    const msg = messages[key] ?? key;
    return msg.replace(/\{(\d+)\}/g, (m, i) => (i < args.length ? String(args[i]) : m));
  }

  function modal() {
    const Modal = window.tabler?.Modal || window.tabler?.bootstrap?.Modal || window.bootstrap?.Modal;
    return modalEl && Modal ? Modal.getOrCreateInstance(modalEl) : null;
  }

  function initEditors(root) {
    if (!window.CodeMirror) return;
    root.querySelectorAll('textarea[data-editor]').forEach((el) => {
      if (el._cm) return;
      const readOnly = el.dataset.editor === 'readonly';
      el._cm = window.CodeMirror.fromTextArea(el, {
        lineNumbers: true,
        indentWithTabs: true,
        tabSize: 4,
        indentUnit: 4,
        lineWrapping: false,
        readOnly: readOnly,
        viewportMargin: Infinity,
        extraKeys: { Tab: (cm) => cm.replaceSelection('\t') },
      });
      if (readOnly) el._cm.getWrapperElement().parentElement.classList.add('cm-readonly');
      if (el.placeholder) addPlaceholder(el._cm, el.placeholder);
    });
  }

  function addPlaceholder(cm, text) {
    const ph = document.createElement('div');
    ph.className = 'cm-placeholder';
    ph.textContent = text;
    cm.display.lineSpace.insertBefore(ph, cm.display.lineSpace.firstChild);
    const toggle = () => { ph.hidden = cm.getValue() !== ''; };
    cm.on('change', toggle);
    toggle();
  }

  function refreshEditors(root) {
    root.querySelectorAll('textarea[data-editor]').forEach((el) => el._cm && el._cm.refresh());
  }

  function followRedirect(res) {
    const to = res.headers.get('X-Redirect');
    if (to) {
      window.location.href = to;
      return true;
    }
    return false;
  }

  async function loadModal(url) {
    const res = await fetch(url, { headers: { 'X-Requested-With': 'fetch' } });
    if (followRedirect(res)) return;
    if (!res.ok) {
      alert(t('js.load_failed', res.status));
      return;
    }
    const content = modalEl.querySelector('.modal-content');
    content.innerHTML = await res.text();
    initEditors(content);
    modal()?.show();
  }

  document.addEventListener('click', (e) => {
    const confirmEl = e.target.closest('[data-confirm]');
    if (confirmEl && !window.confirm(confirmEl.dataset.confirm)) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }

    const modalLink = e.target.closest('[data-modal-url]');
    if (modalLink) {
      e.preventDefault();
      loadModal(modalLink.dataset.modalUrl);
      return;
    }

    const testBtn = e.target.closest('[data-test-connection]');
    if (testBtn) {
      e.preventDefault();
      testConnection(testBtn);
    }

    const storageBtn = e.target.closest('[data-test-storage]');
    if (storageBtn) {
      e.preventDefault();
      testStorage(storageBtn);
    }
  });

  async function testStorage(btn) {
    const form = document.querySelector(btn.dataset.testStorage);
    const out = document.querySelector(btn.dataset.testResult);
    btn.classList.add('btn-loading');
    try {
      const res = await fetch('/global/storage/test', {
        method: 'POST',
        body: new FormData(form),
        headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': csrf },
      });
      if (followRedirect(res)) return;
      const st = await res.json();
      out.className = 'form-hint ' + (st.OK ? 'text-success' : 'text-danger');
      out.textContent = st.Message;
    } catch (err) {
      out.className = 'form-hint text-danger';
      out.textContent = String(err);
    } finally {
      btn.classList.remove('btn-loading');
    }
  }

  // data-confirm-replace asks for confirmation when the form submits mode=replace.
  document.addEventListener('submit', (e) => {
    const form = e.target;
    if (form.dataset.confirmReplace === undefined) return;
    const mode = form.querySelector('input[name="mode"]:checked')?.value;
    if (mode === 'replace' && !window.confirm(form.dataset.confirmReplace)) e.preventDefault();
  });

  document.addEventListener('submit', async (e) => {
    const form = e.target;
    if (!form.matches('form[data-ajax]')) return;
    e.preventDefault();

    form.querySelectorAll('textarea[data-editor]').forEach((el) => el._cm && el._cm.save());
    const btn = form.querySelector('[type="submit"]') || document.querySelector('[form="' + form.id + '"][type="submit"]');
    if (btn) btn.classList.add('btn-loading');

    try {
      const res = await fetch(form.action, {
        method: 'POST',
        body: new FormData(form),
        headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': csrf },
      });
      if (followRedirect(res)) return;
      const container = form.closest('.modal-content');
      if (container) {
        container.innerHTML = await res.text();
        initEditors(container);
      } else {
        alert(t('js.save_failed', res.status));
      }
    } catch (err) {
      alert(t('js.save_failed', err));
    } finally {
      if (btn) btn.classList.remove('btn-loading');
    }
  });

  async function testConnection(btn) {
    const input = document.querySelector(btn.dataset.testConnection);
    const out = document.querySelector(btn.dataset.testResult);
    const body = new FormData();
    body.append('url', input.value);
    btn.classList.add('btn-loading');
    try {
      const res = await fetch('/global/test', {
        method: 'POST',
        body: body,
        headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': csrf },
      });
      if (followRedirect(res)) return;
      const st = await res.json();
      out.className = 'form-hint ' + (st.Reachable ? 'text-success' : 'text-danger');
      out.textContent = st.Reachable ? t('js.connected', st.URL) : st.Error;
    } catch (err) {
      out.className = 'form-hint text-danger';
      out.textContent = String(err);
    } finally {
      btn.classList.remove('btn-loading');
    }
  }

  // data-show-when="name=a|b" shows an element while radio `name` has value a or b.
  function syncShowWhen() {
    document.querySelectorAll('[data-show-when]').forEach((el) => {
      const [name, values] = el.dataset.showWhen.split('=');
      const scope = el.closest('form') || document;
      const checked = scope.querySelector('input[name="' + name + '"]:checked');
      const show = !!checked && values.split('|').includes(checked.value);
      const wasHidden = el.hidden;
      el.hidden = !show;
      if (show && wasHidden) refreshEditors(el);
    });
  }
  document.addEventListener('change', (e) => {
    if (e.target.matches('input[type="radio"]')) syncShowWhen();
  });

  // CodeMirror cannot measure itself while hidden in a tab or modal.
  document.addEventListener('shown.bs.tab', () => refreshEditors(document));
  modalEl?.addEventListener('shown.bs.modal', () => refreshEditors(modalEl));

  function initLogs(root) {
    if (!root) return;
    const consoleEl = root.querySelector('[data-logs-console]');
    const sizeEl = root.querySelector('[data-logs-size]');
    const liveBtn = root.querySelector('[data-logs-live]');
    const downloadLink = root.querySelector('[data-logs-download]');
    const filter = (name) => root.querySelector('[data-logs-filter="' + name + '"]');
    let live = true;
    let stream = null;
    let loadSeq = 0;
    let lastSeq = 0;
    let searchTimer = null;

    const params = (withLimit) => {
      const p = new URLSearchParams();
      ['source', 'level', 'q'].forEach((n) => { if (filter(n).value) p.set(n, filter(n).value); });
      if (withLimit) p.set('limit', filter('limit').value);
      return p.toString();
    };

    const formatSize = (n) => {
      if (n < 1024) return n + ' B';
      if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
      return (n / 1024 / 1024).toFixed(1) + ' MB';
    };

    const lineEl = (e) => {
      const div = document.createElement('div');
      div.className = 'log-line log-' + String(e.level || '').toLowerCase();
      div.textContent = e.text;
      return div;
    };

    const atBottom = () => consoleEl.scrollHeight - consoleEl.scrollTop - consoleEl.clientHeight < 40;
    const trim = () => {
      const max = parseInt(filter('limit').value, 10) || 200;
      while (consoleEl.childElementCount > max) consoleEl.firstElementChild.remove();
    };

    async function load() {
      const seq = ++loadSeq;
      try {
        const res = await fetch('/logs/entries?' + params(true), { headers: { 'X-Requested-With': 'fetch' } });
        if (followRedirect(res) || seq !== loadSeq) return;
        if (!res.ok) throw new Error('status ' + res.status);
        const data = await res.json();
        if (seq !== loadSeq) return;
        consoleEl.replaceChildren(...data.entries.map(lineEl));
        lastSeq = data.entries.reduce((m, e) => Math.max(m, e.seq), lastSeq);
        if (!data.entries.length) consoleEl.textContent = t('js.logs.empty');
        sizeEl.textContent = formatSize(data.size);
        consoleEl.scrollTop = consoleEl.scrollHeight;
      } catch (err) {
        consoleEl.textContent = t('js.load_failed', err);
      }
    }

    function connect() {
      disconnect();
      if (!live || !window.EventSource) return;
      stream = new EventSource('/logs/stream?' + params(false));
      stream.onmessage = (msg) => {
        const e = JSON.parse(msg.data);
        if (e.seq <= lastSeq) return;
        lastSeq = e.seq;
        if (!consoleEl.firstElementChild) consoleEl.textContent = '';
        const stick = atBottom();
        consoleEl.appendChild(lineEl(e));
        trim();
        if (stick) consoleEl.scrollTop = consoleEl.scrollHeight;
      };
    }

    function disconnect() {
      if (stream) stream.close();
      stream = null;
    }

    function setLive(on) {
      live = on;
      liveBtn.classList.toggle('btn-success', on);
      liveBtn.textContent = on ? t('js.logs.live') : t('js.logs.paused');
      liveBtn.setAttribute('aria-pressed', on ? 'true' : 'false');
      if (on) {
        load();
        connect();
      } else {
        disconnect();
      }
    }

    function reload() {
      const p = params(false);
      downloadLink.href = '/logs/download' + (p ? '?' + p : '');
      history.replaceState(null, '', '/logs?source=' + encodeURIComponent(filter('source').value));
      load();
      if (live) connect();
    }

    ['source', 'level', 'limit'].forEach((n) => filter(n).addEventListener('change', reload));
    filter('q').addEventListener('input', () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(reload, 300);
    });
    liveBtn.addEventListener('click', () => setLive(!live));
    root.querySelector('[data-logs-refresh]').addEventListener('click', load);
    window.addEventListener('pagehide', disconnect);

    reload();
  }

  function initHostFilter(root) {
    const q = root?.querySelector('[data-filter-q]');
    if (!q) return;
    const rows = Array.from(root.querySelectorAll('[data-filter-row]'));
    const selects = Array.from(root.querySelectorAll('[data-filter-tag]'));
    const emptyRow = root.querySelector('[data-filter-empty]');
    const countEl = root.querySelector('[data-filter-count]');
    const resetBtn = root.querySelector('[data-filter-reset]');
    const storageKey = 'host-filter:' + location.pathname;

    const tagsOf = (row, kind) =>
      Array.from(row.querySelectorAll('[data-tag="' + kind + '"]'), (el) => el.textContent.trim());
    const textOf = (row) =>
      Array.from(row.querySelectorAll('[data-filter-text]'), (el) => el.textContent).join(' ').toLowerCase();
    const items = rows.map((row) => ({ row, text: textOf(row) }));

    selects.forEach((sel) => {
      const kind = sel.dataset.filterTag;
      const names = [...new Set(rows.flatMap((row) => tagsOf(row, kind)))]
        .sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' }));
      names.forEach((name) => sel.add(new Option(name, name)));
      sel.hidden = names.length === 0;
    });

    function apply() {
      const terms = q.value.toLowerCase().split(/\s+/).filter(Boolean);
      const wanted = selects.filter((s) => s.value).map((s) => [s.dataset.filterTag, s.value]);
      let shown = 0;
      items.forEach(({ row, text }) => {
        const match = terms.every((t) => text.includes(t)) &&
          wanted.every(([kind, value]) => tagsOf(row, kind).includes(value));
        row.hidden = !match;
        if (match) shown++;
      });
      const active = terms.length > 0 || wanted.length > 0;
      emptyRow.hidden = shown > 0;
      resetBtn.hidden = !active;
      countEl.textContent = active ? t('js.filter.count', shown, rows.length) : t('js.filter.total', rows.length);
      try {
        sessionStorage.setItem(storageKey, JSON.stringify({
          q: q.value,
          tags: Object.fromEntries(selects.map((s) => [s.dataset.filterTag, s.value])),
        }));
      } catch (_) { /* storage unavailable */ }
    }

    try {
      const saved = JSON.parse(sessionStorage.getItem(storageKey) || 'null');
      if (saved) {
        q.value = saved.q || '';
        selects.forEach((s) => {
          const v = saved.tags?.[s.dataset.filterTag] || '';
          if (Array.from(s.options).some((o) => o.value === v)) s.value = v;
        });
      }
    } catch (_) { /* ignore corrupt state */ }

    q.addEventListener('input', apply);
    selects.forEach((s) => s.addEventListener('change', apply));
    resetBtn.addEventListener('click', () => {
      q.value = '';
      selects.forEach((s) => { s.value = ''; });
      apply();
      q.focus();
    });
    document.addEventListener('keydown', (e) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.target.closest('input, textarea, select, [contenteditable], .modal.show')) return;
      e.preventDefault();
      q.focus();
    });

    apply();
  }

  // data-paginate="N" shows N [data-page-item] children per page with a pager below.
  function initPaginate(list) {
    const size = parseInt(list.dataset.paginate, 10) || 10;
    const items = Array.from(list.querySelectorAll('[data-page-item]'));
    const pages = Math.ceil(items.length / size);
    if (pages <= 1) return;

    const footer = document.createElement('div');
    footer.className = 'card-footer d-flex align-items-center';
    const info = document.createElement('p');
    info.className = 'm-0 text-secondary small';
    const nav = document.createElement('ul');
    nav.className = 'pagination m-0 ms-auto';
    footer.append(info, nav);
    list.after(footer);

    const pageItem = (label, page, { active = false, disabled = false, aria } = {}) => {
      const li = document.createElement('li');
      li.className = 'page-item' + (active ? ' active' : '') + (disabled ? ' disabled' : '');
      const a = document.createElement('a');
      a.className = 'page-link';
      a.href = '#';
      a.textContent = label;
      if (aria) a.setAttribute('aria-label', aria);
      if (active) a.setAttribute('aria-current', 'page');
      if (!disabled && !active) a.addEventListener('click', (e) => { e.preventDefault(); show(page); });
      li.appendChild(a);
      return li;
    };

    function show(page) {
      const start = (page - 1) * size;
      items.forEach((el, i) => { el.hidden = i < start || i >= start + size; });
      info.textContent = t('js.pager.info', start + 1, Math.min(start + size, items.length), items.length);
      const links = [pageItem('‹', page - 1, { disabled: page === 1, aria: t('js.pager.prev') })];
      for (let p = 1; p <= pages; p++) {
        if (p === 1 || p === pages || Math.abs(p - page) <= 1) {
          links.push(pageItem(String(p), p, { active: p === page }));
        } else if (Math.abs(p - page) === 2) {
          links.push(pageItem('…', p, { disabled: true }));
        }
      }
      links.push(pageItem('›', page + 1, { disabled: page === pages, aria: t('js.pager.next') }));
      nav.replaceChildren(...links);
    }

    show(1);
  }

  initEditors(document);
  syncShowWhen();
  document.querySelectorAll('[data-paginate]').forEach(initPaginate);
  initLogs(document.querySelector('[data-logs]'));
  initHostFilter(document.querySelector('[data-host-filter]'));
})();
