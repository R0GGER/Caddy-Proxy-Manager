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

  // File uploads go through XMLHttpRequest for a progress bar; the server
  // answers with X-Redirect back to the file list.
  document.addEventListener('submit', (e) => {
    const form = e.target;
    if (!form.matches('form[data-upload]')) return;
    e.preventDefault();
    const progress = form.querySelector('[data-upload-progress]');
    const bar = progress?.querySelector('.progress-bar');
    const status = form.querySelector('[data-upload-status]');
    const btn = form.querySelector('[type="submit"]');
    btn?.classList.add('btn-loading');
    if (progress) progress.hidden = false;
    const xhr = new XMLHttpRequest();
    xhr.open('POST', form.action);
    xhr.setRequestHeader('X-Requested-With', 'fetch');
    xhr.setRequestHeader('X-CSRF-Token', csrf);
    xhr.upload.addEventListener('progress', (ev) => {
      if (!ev.lengthComputable) return;
      const pct = Math.round((ev.loaded / ev.total) * 100);
      if (bar) bar.style.width = pct + '%';
      if (status) status.textContent = t('js.upload_progress', pct);
    });
    const done = (msg) => {
      btn?.classList.remove('btn-loading');
      if (progress) progress.hidden = true;
      if (status) status.textContent = '';
      alert(msg);
    };
    xhr.addEventListener('load', () => {
      const to = xhr.getResponseHeader('X-Redirect');
      if (to) window.location.href = to;
      else done(t('js.save_failed', xhr.status));
    });
    xhr.addEventListener('error', () => done(t('js.save_failed', 'network')));
    xhr.send(new FormData(form));
  });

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

  // data-show-when="name=a|b" shows an element while radio `name` has value a
  // or b; a checked checkbox has the value "on".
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
    if (e.target.matches('input[type="radio"], input[type="checkbox"]')) syncShowWhen();
  });

  // The badge preview in the snippet form follows its text, colours and style.
  function syncBadgePreview(form) {
    const preview = form.querySelector('[data-badge-preview]');
    const val = (name) => form.querySelector('[name="' + name + '"]:is(select, input[type="text"], :checked)')?.value || '';
    const text = val('badge_text').trim();
    const dot = val('badge_type') === 'dot';
    const color = val('badge_dot_color');
    const cls = dot
      ? ['status-dot', color && 'status-' + color, form.querySelector('[name="badge_dot_animated"]').checked && 'status-dot-animated']
      : ['badge', val('badge_bg'), val('badge_fg')];
    if (val('badge_style') !== 'inline') cls.push('badge-notification');
    preview.className = cls.filter(Boolean).join(' ');
    preview.textContent = dot ? '' : text;
    preview.title = dot ? text : '';
    preview.hidden = dot ? color === '' : text === '';
  }
  ['input', 'change'].forEach((type) => document.addEventListener(type, (e) => {
    const form = e.target.closest('[data-badge-form]');
    if (form) syncBadgePreview(form);
  }));

  // data-fit keeps a row of items on one line: items that do not fit are
  // hidden and a "+N" tag lists them in its tooltip.
  function fitLine(el) {
    el.classList.remove('is-fitted');
    el.querySelector(':scope > .fit-more')?.remove();
    const items = Array.from(el.children);
    items.forEach((i) => { i.hidden = false; });
    if (el.scrollWidth <= el.clientWidth) return;
    const more = document.createElement('span');
    more.className = 'tag tag-meta fit-more';
    el.append(more);
    const hidden = [];
    for (let i = items.length - 1; i > 0 && el.scrollWidth > el.clientWidth; i--) {
      items[i].hidden = true;
      hidden.unshift(items[i].textContent.trim());
      more.textContent = '+' + hidden.length;
    }
    if (hidden.length) more.title = hidden.join(', ');
    else more.remove();
    el.classList.add('is-fitted');
  }
  if (window.ResizeObserver) {
    const fitObserver = new ResizeObserver((entries) => entries.forEach((e) => fitLine(e.target)));
    document.querySelectorAll('[data-fit]').forEach((el) => fitObserver.observe(el));
    document.fonts?.ready.then(() => document.querySelectorAll('[data-fit]').forEach(fitLine));
  }

  // A favicon or Gravatar that fails to load leaves the placeholder visible.
  document.addEventListener('error', (e) => {
    if (e.target.tagName === 'IMG') e.target.closest('.favicon, .avatar')?.classList.add('is-missing');
  }, true);
  document.querySelectorAll('.favicon img, .avatar > img').forEach((img) => {
    if (img.complete && img.naturalWidth === 0) img.closest('.favicon, .avatar').classList.add('is-missing');
  });

  function setFaviconSrc(img, src) {
    img.closest('.favicon')?.classList.remove('is-missing');
    img.src = src;
  }

  function isFaviconURL(v) {
    try {
      const u = new URL(v);
      return u.protocol === 'http:' || u.protocol === 'https:';
    } catch (_) {
      return false;
    }
  }

  // Rebuild the custom favicon row when the domains field changes. A host has
  // one favicon, that of its first domain.
  function syncFaviconFields(form) {
    const box = form.querySelector('[data-favicon-fields]');
    const input = form.querySelector('#domains');
    if (!box || !input) return;
    const rows = box.querySelector('[data-favicon-rows]');
    const tpl = box.querySelector('template[data-favicon-template]');
    const existing = new Map();
    rows.querySelectorAll('[data-favicon-row]').forEach((row) => {
      existing.set(row.querySelector('input[name="favicon_domain"]').value, row);
    });
    const domains = input.value.split(/[\s,;]+/).map((d) => d.trim().toLowerCase()).filter(Boolean).slice(0, 1);
    const next = domains.map((d) => {
      let row = existing.get(d);
      if (!row) {
        row = tpl.content.firstElementChild.cloneNode(true);
        row.querySelector('input[name="favicon_domain"]').value = d;
        row.querySelector('[data-favicon-domain]').textContent = d;
        const img = row.querySelector('img');
        img.dataset.autoSrc = '/favicon/' + encodeURIComponent(d);
        setFaviconSrc(img, img.dataset.autoSrc);
      }
      return row;
    });
    rows.replaceChildren(...next);
    box.hidden = next.length === 0;
  }

  // The folder of a new file server host follows its first domain until the
  // user types a folder of their own.
  function syncFolderField(form) {
    const folder = form.querySelector('#folder');
    const input = form.querySelector('#domains');
    if (!folder || !input) return;
    if (folder.dataset.auto === '1') {
      const first = input.value.split(/[\s,;]+/).map((d) => d.trim().toLowerCase()).find(Boolean) || '';
      folder.value = first.replaceAll('*', 'wildcard').replaceAll(':', '_');
    }
    const path = form.querySelector('[data-folder-path]');
    if (path) path.textContent = path.dataset.root + '/' + (folder.value.trim().replace(/^\/+|\/+$/g, '') || '…');
  }

  document.addEventListener('input', (e) => {
    const form = e.target.closest('form');
    if (!form) return;
    if (e.target.matches('#domains')) {
      syncFaviconFields(form);
      syncFolderField(form);
      return;
    }
    if (e.target.matches('#folder')) {
      e.target.dataset.auto = e.target.value.trim() === '' ? '1' : '0';
      syncFolderField(form);
      return;
    }
    if (e.target.matches('input[name="favicon_url"]')) {
      const row = e.target.closest('[data-favicon-row]');
      const img = row?.querySelector('img');
      if (!img) return;
      const v = e.target.value.trim();
      if (v === '' || isFaviconURL(v)) {
        setFaviconSrc(img, v || img.dataset.autoSrc);
        hideFaviconResults(row);
      } else {
        searchFavicons(row, v);
      }
    }
  });

  // Icon search in the favicon field: a name (e.g. "plex") is looked up in the
  // faviconapi.com service catalogs; picking a result fills in its image URL.
  const faviconAPI = 'https://faviconapi.com';
  const faviconProviders = ['selfhst', 'dashboardicons', 'thesvg', 'svgl'];
  let faviconTimer = null;
  let faviconQuery = '';

  function hideFaviconResults(row) {
    const box = row?.querySelector('[data-favicon-results]');
    if (box) box.hidden = true;
  }

  function searchFavicons(row, q) {
    clearTimeout(faviconTimer);
    const box = row.querySelector('[data-favicon-results]');
    if (q.length < 2) {
      box.hidden = true;
      return;
    }
    faviconTimer = setTimeout(async () => {
      faviconQuery = q;
      box.replaceChildren(faviconNote(t('js.favicon_searching')));
      box.hidden = false;
      let data;
      try {
        const res = await fetch(faviconAPI + '/services/resolve/' + encodeURIComponent(q));
        data = res.ok ? await res.json() : null;
      } catch (_) {
        data = null;
      }
      if (q !== faviconQuery) return;
      const items = [];
      const seen = new Set();
      faviconProviders.forEach((p) => {
        (data?.providers?.[p]?.candidates || []).slice(0, 6).forEach((c) => {
          const url = faviconAPI + '/' + p + '/128/png/' + encodeURIComponent(c.slug);
          if (seen.has(url)) return;
          seen.add(url);
          items.push(faviconResult(row, url, c.label || c.slug, p));
        });
      });
      box.replaceChildren(...(items.length ? items : [faviconNote(t('js.favicon_none'))]));
    }, 300);
  }

  function faviconNote(text) {
    const el = document.createElement('div');
    el.className = 'list-group-item small text-secondary';
    el.textContent = text;
    return el;
  }

  function faviconResult(row, url, label, provider) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'list-group-item list-group-item-action d-flex align-items-center gap-2';
    const img = document.createElement('img');
    img.src = url;
    img.alt = '';
    img.width = 24;
    img.height = 24;
    img.loading = 'lazy';
    img.addEventListener('error', () => btn.remove());
    const name = document.createElement('span');
    name.className = 'text-truncate';
    name.textContent = label;
    const src = document.createElement('span');
    src.className = 'ms-auto small text-secondary';
    src.textContent = provider;
    btn.append(img, name, src);
    btn.addEventListener('mousedown', (e) => e.preventDefault());
    btn.addEventListener('click', () => {
      const input = row.querySelector('input[name="favicon_url"]');
      input.value = url;
      input.dispatchEvent(new Event('input', { bubbles: true }));
      input.focus();
    });
    return btn;
  }

  document.addEventListener('focusout', (e) => {
    if (e.target.matches?.('input[name="favicon_url"]')) hideFaviconResults(e.target.closest('[data-favicon-row]'));
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && e.target.matches?.('input[name="favicon_url"]')) {
      const row = e.target.closest('[data-favicon-row]');
      const box = row?.querySelector('[data-favicon-results]');
      if (box && !box.hidden) {
        e.stopPropagation();
        box.hidden = true;
      }
    }
  }, true);

  // CodeMirror cannot measure itself while hidden in a tab, collapse or modal.
  document.addEventListener('shown.bs.tab', () => refreshEditors(document));
  document.addEventListener('shown.bs.collapse', (e) => refreshEditors(e.target));

  if (document.querySelector('[data-caddy-status]')) {
    fetch('/status', { headers: { Accept: 'application/json' } })
      .then((r) => r.json())
      .then((s) => {
        const state = s.Reachable ? 'online' : 'offline';
        document.querySelector(`[data-caddy-status="${state}"]`)?.classList.remove('d-none');
      })
      .catch(() => {});
  }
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

  // Up/down dots of the host lists follow the live state from the server.
  function initHealth() {
    if (!document.querySelector('[data-health]') || !window.EventSource) return;
    const dots = () => document.querySelectorAll('[data-health]');
    const timeFmt = new Intl.DateTimeFormat(document.documentElement.lang || undefined, { timeStyle: 'medium' });
    const labels = { up: t('js.health.up'), down: t('js.health.down'), unknown: t('js.health.unknown') };

    const stateOf = (res) => (labels[res?.state] ? res.state : 'unknown');
    const describe = (side, res) => {
      const parts = [t(side === 'src' ? 'js.health.source' : 'js.health.destination') + ': ' + labels[stateOf(res)]];
      if (res?.code) parts.push(String(res.code));
      if (res?.error) parts.push(res.error);
      if (res?.ms && !res.error) parts.push(res.ms + ' ms');
      if (res?.checked) parts.push(t('js.health.checked', timeFmt.format(new Date(res.checked * 1000))));
      return parts.join(' - ');
    };

    // A bar (side "both") is down when a side is down, else up when a side is up.
    const apply = (dot, pair) => {
      let state, title;
      if (dot.dataset.healthSide === 'both') {
        const states = [stateOf(pair?.src), stateOf(pair?.dst)];
        state = states.includes('down') ? 'down' : states.includes('up') ? 'up' : 'unknown';
        title = describe('src', pair?.src) + '\n' + describe('dst', pair?.dst);
      } else {
        const res = pair?.[dot.dataset.healthSide];
        state = stateOf(res);
        title = describe(dot.dataset.healthSide, res);
      }
      dot.classList.remove('health-up', 'health-down', 'health-unknown');
      dot.classList.add('health-' + state);
      dot.title = title;
      dot.setAttribute('aria-label', title);
    };

    const stream = new EventSource('/hosts/health/stream');
    stream.onmessage = (msg) => {
      const e = JSON.parse(msg.data);
      if (e.type === 'reset') {
        dots().forEach((dot) => dot.remove());
        stream.close();
        return;
      }
      const hosts = e.hosts || {};
      dots().forEach((dot) => {
        const pair = hosts[dot.dataset.health];
        if (!pair && e.type !== 'snapshot') return;
        apply(dot, pair);
      });
    };
    window.addEventListener('pagehide', () => stream.close());
  }

  document.addEventListener('change', (e) => {
    if (e.target.matches('[data-submit-on-change]')) e.target.form?.requestSubmit();
  });

  // The interval field only matters while the up/down checks are on.
  document.querySelectorAll('[data-health-switch]').forEach((sw) => {
    const fields = sw.form?.querySelectorAll('[data-health-interval]') || [];
    sw.addEventListener('change', () => fields.forEach((field) => { field.disabled = !sw.checked; }));
  });

  initEditors(document);
  syncShowWhen();
  document.querySelectorAll('[data-paginate]').forEach(initPaginate);
  initLogs(document.querySelector('[data-logs]'));
  initHostFilter(document.querySelector('[data-host-filter]'));
  initHealth();
})();
