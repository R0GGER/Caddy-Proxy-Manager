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

  // goTo navigates to url; a url that only differs from the current page in
  // its #hash would just scroll, so the page is reloaded instead.
  function goTo(url) {
    const next = new URL(url, window.location.href);
    if (next.pathname + next.search === window.location.pathname + window.location.search) {
      window.location.hash = next.hash;
      window.location.reload();
      return;
    }
    window.location.href = next.href;
  }

  function followRedirect(res) {
    const to = res.headers.get('X-Redirect');
    if (to) {
      goTo(to);
      return true;
    }
    return false;
  }

  // cssColorToHex turns any CSS colour (Tabler uses oklch) into #rrggbb.
  function cssColorToHex(color) {
    const ctx = document.createElement('canvas').getContext('2d');
    ctx.fillStyle = color;
    ctx.fillRect(0, 0, 1, 1);
    const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
    return '#' + [r, g, b].map((v) => v.toString(16).padStart(2, '0')).join('');
  }

  // Coloris on input[data-colorpicker], with the swatches from the optional
  // data-swatches. The field lies invisibly over a custom color swatch: a pick sets the value
  // and color of the radio in the same label. The picker lives inside the
  // modal, otherwise the modal's focus trap keeps its hex field from focus.
  function initColorPickers(root) {
    if (!window.Coloris) return;
    root.querySelectorAll('input[data-colorpicker][id]').forEach((el) => {
      const modal = el.closest('.modal');
      const opts = {
        el: '#' + el.id,
        parent: modal ? '#' + modal.id : null,
        wrap: false,
        format: 'hex',
        alpha: false,
        selectInput: false,
        focusInput: true,
        themeMode: document.documentElement.getAttribute('data-bs-theme') === 'dark' ? 'dark' : 'light',
        swatches: (el.dataset.swatches || '').split(',').filter(Boolean),
      };
      window.Coloris(opts);
      window.Coloris.setInstance(opts.el, opts);
      const label = el.closest('label');
      const radio = label?.querySelector('input[type=radio]');
      if (!radio) return;
      el.addEventListener('input', () => {
        if (!/^#[0-9a-f]{6}$/i.test(el.value)) return;
        radio.value = el.value;
        radio.checked = true;
        label.style.setProperty('--custom', el.value);
      });
      el.addEventListener('click', () => {
        if (radio.value) {
          radio.checked = true;
          return;
        }
        const swatch = label.parentElement.querySelector('input[type=radio]:checked + .form-colorinput-color');
        if (swatch && !swatch.matches('.color-swatch-none')) el.value = cssColorToHex(getComputedStyle(swatch).backgroundColor);
      });
      radio.addEventListener('change', () => {
        if (radio.checked && !radio.value) el.click();
      });
    });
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
    initColorPickers(content);
    initCopyButtons(content);
    syncShowWhen();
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

    const mailBtn = e.target.closest('[data-test-mail]');
    if (mailBtn) {
      e.preventDefault();
      testMail(mailBtn);
    }

    const copyBtn = e.target.closest('[data-copy]');
    if (copyBtn) {
      e.preventDefault();
      copyText(copyBtn);
    }
  });

  async function testMail(btn) {
    const form = document.querySelector(btn.dataset.testMail);
    const out = document.querySelector(btn.dataset.testResult);
    btn.classList.add('btn-loading');
    try {
      const res = await fetch('/global/mail/test', {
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

  // data-copy="#id" copies the value or text of the element to the clipboard.
  async function copyText(btn) {
    const src = document.querySelector(btn.dataset.copy);
    if (!src) return;
    const text = src.value ?? src.textContent;
    try {
      await navigator.clipboard.writeText(text);
    } catch (_) {
      src.select?.();
      document.execCommand('copy');
    }
    const label = btn.querySelector('span');
    if (label) {
      const before = label.textContent;
      label.textContent = t('js.copied');
      setTimeout(() => { label.textContent = before; }, 2000);
    }
  }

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
    const btn = e.submitter || form.querySelector('[type="submit"]');
    btn?.classList.add('btn-loading');
    if (progress) progress.hidden = false;
    const xhr = new XMLHttpRequest();
    // getAttribute: a control named "action" would shadow form.action.
    xhr.open('POST', form.getAttribute('action'));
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
      if (to) goTo(to);
      else done(t('js.save_failed', xhr.status));
    });
    xhr.addEventListener('error', () => done(t('js.save_failed', 'network')));
    xhr.send(new FormData(form, e.submitter));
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
        initColorPickers(container);
        initCopyButtons(container);
        syncShowWhen();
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

  // data-show-when="name=a|b" shows an element while radio or select `name`
  // has value a or b; a checked checkbox has the value "on". A leading "!"
  // negates a condition. Conditions separated by a comma show it when any of
  // them holds.
  function syncShowWhen() {
    document.querySelectorAll('[data-show-when]').forEach((el) => {
      const scope = el.closest('form') || document;
      const show = el.dataset.showWhen.split(',').some((cond) => {
        const negate = cond.startsWith('!');
        const [name, values] = (negate ? cond.slice(1) : cond).split('=');
        const field = scope.querySelector('select[name="' + name + '"], input[name="' + name + '"]:checked');
        return negate !== (!!field && values.split('|').includes(field.value));
      });
      const wasHidden = el.hidden;
      el.hidden = !show;
      if (show && wasHidden) refreshEditors(el);
    });
  }
  document.addEventListener('change', (e) => {
    if (e.target.matches('input[type="radio"], input[type="checkbox"], select')) syncShowWhen();
  });

  // The Turnstile test widget on Settings > Login protection uses the site key
  // in the form, so saving can prove that the keys work before enabling them.
  const turnstileBox = document.querySelector('[data-turnstile-test]');
  if (turnstileBox) {
    const widget = turnstileBox.querySelector('[data-turnstile-widget]');
    const enabled = turnstileBox.querySelector('[name="turnstile_enabled"]');
    const siteKey = turnstileBox.querySelector('[name="turnstile_site_key"]');
    let widgetId = null;
    let loading = null;
    const loadScript = () => loading || (loading = new Promise((resolve, reject) => {
      const s = document.createElement('script');
      s.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';
      s.async = true;
      s.onload = () => resolve(window.turnstile);
      s.onerror = () => { loading = null; reject(new Error('Turnstile script not loaded')); };
      document.head.appendChild(s);
    }));
    const renderTest = async () => {
      const key = siteKey.value.trim();
      if (!enabled.checked || key === '') return;
      try {
        const ts = await loadScript();
        if (widgetId !== null) ts.remove(widgetId);
        widgetId = ts.render(widget, { sitekey: key, language: document.documentElement.lang || 'auto' });
      } catch (err) {
        widget.textContent = String(err);
      }
    };
    enabled.addEventListener('change', renderTest);
    siteKey.addEventListener('change', renderTest);
    renderTest();
  }

  // The badge preview in the snippet and host forms follows the type, text,
  // icon, colours and style.
  function syncBadgePreview(form) {
    const preview = form.querySelector('[data-badge-preview]');
    const val = (name) => form.querySelector('[name="' + name + '"]:is(select, input[type="text"], :checked)')?.value || '';
    const text = val('badge_text').trim();
    const type = val('badge_type') || 'text';
    const icon = val('badge_icon').trim().toLowerCase().replace(/^ti-/, '');
    const color = val('badge_dot_color');
    const hex = color.startsWith('#');
    const light = form.querySelector('[name="badge_light"]')?.checked;
    let cls;
    if (type === 'dot') {
      cls = ['status-dot', color && !hex && 'status-' + color, form.querySelector('[name="badge_dot_animated"]').checked && 'status-dot-animated'];
    } else if (type === 'icon') {
      cls = ['badge-icon ti', icon && 'ti-' + icon, color && !hex && 'text-' + color];
    } else if (!color) {
      cls = ['badge'];
    } else if (hex) {
      cls = ['badge', light ? 'badge-custom-lt' : 'badge-custom'];
    } else {
      cls = ['badge', light ? 'bg-' + color + '-lt' : 'bg-' + color + ' text-' + color + '-fg'];
    }
    ['--tblr-status-color', 'color', '--badge', '--badge-fg'].forEach((p) => preview.style.removeProperty(p));
    if (hex && type === 'text') {
      // Same threshold as Badge.BadgeHexFG.
      const n = parseInt(color.slice(1), 16);
      const luma = (0.299 * (n >> 16 & 255) + 0.587 * (n >> 8 & 255) + 0.114 * (n & 255)) / 255;
      preview.style.setProperty('--badge', color);
      preview.style.setProperty('--badge-fg', luma > 0.6 ? '#1d273b' : '#ffffff');
    } else if (hex) {
      preview.style.setProperty(type === 'dot' ? '--tblr-status-color' : 'color', color);
    }
    if (val('badge_style') !== 'inline') cls.push('badge-notification');
    preview.className = cls.filter(Boolean).join(' ');
    preview.textContent = type === 'text' ? text : '';
    preview.title = type === 'text' ? '' : text;
    preview.hidden = type === 'dot' ? color === '' : type === 'icon' ? icon === '' : text === '';
    const iconPreview = form.querySelector('[data-badge-icon-preview]');
    if (iconPreview) iconPreview.className = 'ti icon ' + (icon ? 'ti-' + icon : 'ti-question-mark');
    form.querySelectorAll('[data-badge-icon]').forEach((b) => b.classList.toggle('active', b.dataset.badgeIcon === icon));
  }
  ['input', 'change'].forEach((type) => document.addEventListener(type, (e) => {
    const form = e.target.closest('[data-badge-form]');
    if (form) syncBadgePreview(form);
  }));
  document.addEventListener('click', (e) => {
    const pick = e.target.closest('[data-badge-icon]');
    const input = pick?.closest('[data-badge-form]')?.querySelector('[name="badge_icon"]');
    if (!input) return;
    input.value = pick.dataset.badgeIcon;
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });

  // data-fit keeps a row of items on one line: items that do not fit are
  // hidden and a "+N" tag lists them in its tooltip.
  function fitLine(el) {
    el.classList.remove('is-fitted');
    const old = el.querySelector(':scope > .fit-more');
    if (old) popoverClass()?.getInstance(old)?.dispose();
    old?.remove();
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
    if (!hidden.length) more.remove();
    else if (!el.hasAttribute('data-tags-popover') || !popoverClass()) more.title = hidden.join(', ');
    else initTagsPopover(more, items.filter((i) => i.hidden));
    el.classList.add('is-fitted');
  }

  function popoverClass() {
    return window.tabler?.Popover || window.tabler?.bootstrap?.Popover || window.bootstrap?.Popover;
  }

  // The "+N" tag of a [data-tags-popover] line lists the hidden tags in a
  // popover, grouped by their data-group. data-item replaces the text of a tag
  // and its title becomes a note. Hover or focus opens it, a click keeps it open.
  function initTagsPopover(more, tags) {
    const node = (tag, cls, text = '') => {
      const n = document.createElement(tag);
      n.className = cls;
      n.textContent = text;
      return n;
    };
    const groups = new Map();
    tags.forEach((tag) => {
      const item = node('li', 'tags-popover-item');
      item.append(node('span', 'tags-popover-name', tag.dataset.item || tag.textContent.trim()));
      if (tag.title) item.append(node('span', 'tags-popover-note', tag.title));
      const name = tag.dataset.group || '';
      if (!groups.has(name)) groups.set(name, []);
      groups.get(name).push(item);
    });
    const content = node('div', 'tags-popover-groups');
    groups.forEach((items, name) => {
      const group = node('div', 'tags-popover-group');
      const list = node('ul', 'list-unstyled m-0');
      list.append(...items);
      group.append(node('div', 'tags-popover-title', name), list);
      content.append(group);
    });
    more.tabIndex = 0;
    const popover = new (popoverClass())(more, {
      content,
      html: true,
      container: 'body',
      customClass: 'tags-popover',
      placement: 'bottom',
      fallbackPlacements: ['top', 'left'],
      trigger: 'hover focus',
      delay: { show: 150, hide: 100 },
    });
    more.addEventListener('keydown', (e) => { if (e.key === 'Escape') popover.hide(); });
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
    const storageKey = 'host-filter:' + location.pathname + location.search;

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
      root.classList.toggle('filter-active', active);
      syncSeps();
      emptyRow.hidden = shown > 0;
      resetBtn.hidden = !active;
      countEl.textContent = active ? t('js.filter.count', shown, rows.length) : t(countEl.dataset.totalKey || 'js.filter.total', rows.length);
      try {
        sessionStorage.setItem(storageKey, JSON.stringify({
          q: q.value,
          tags: Object.fromEntries(selects.map((s) => [s.dataset.filterTag, s.value])),
        }));
      } catch (_) { /* storage unavailable */ }
      root.dispatchEvent(new CustomEvent('filter:apply'));
    }

    // While filtering, a group heading or separator without matching hosts
    // below it (up to the next one) is hidden.
    function syncSeps() {
      const active = root.classList.contains('filter-active');
      let sep = null, count = 0;
      const flush = () => { if (sep) sep.hidden = active && count === 0; };
      root.querySelectorAll('tbody > tr').forEach((tr) => {
        if (tr.hasAttribute('data-list-sep')) {
          flush();
          sep = tr;
          count = 0;
        } else if (tr.hasAttribute('data-filter-row') && !tr.hidden) {
          count++;
        }
      });
      flush();
    }
    root.addEventListener('rows:reorder', syncSeps);

    // data-filter-default on a select is its value until the user picks one.
    let saved = null;
    try {
      saved = JSON.parse(sessionStorage.getItem(storageKey) || 'null');
    } catch (_) { /* ignore corrupt state */ }
    if (saved) q.value = saved.q || '';
    selects.forEach((s) => {
      const v = saved ? saved.tags?.[s.dataset.filterTag] || '' : s.dataset.filterDefault || '';
      if (Array.from(s.options).some((o) => o.value === v)) s.value = v;
    });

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

  // Row checkboxes ([data-bulk-item], form="bulk-form") select rows for the
  // actions in [data-bulk-bar]. Rows hidden by the filter are never selected.
  // A button with data-bulk-needs="attr" only applies to checkboxes with that
  // attribute; data-bulk-confirm is the message key of its confirmation.
  function initBulkSelect(root) {
    const bar = root?.querySelector('[data-bulk-bar]');
    if (!bar) return;
    const all = root.querySelector('[data-bulk-all]');
    const countEl = bar.querySelector('[data-bulk-count]');
    const items = () => Array.from(root.querySelectorAll('[data-bulk-item]'));
    const visible = (cb) => !cb.closest('tr')?.hidden;
    const checked = () => items().filter((cb) => cb.checked);
    const applies = (btn) => (cb) => !btn.dataset.bulkNeeds || cb.hasAttribute(btn.dataset.bulkNeeds);
    let last = null;

    function sync() {
      items().forEach((cb) => { if (cb.checked && !visible(cb)) cb.checked = false; });
      const sel = checked();
      const shown = items().filter(visible);
      bar.hidden = sel.length === 0;
      countEl.textContent = t('js.bulk.selected', sel.length);
      if (all) {
        all.checked = shown.length > 0 && sel.length === shown.length;
        all.indeterminate = sel.length > 0 && sel.length < shown.length;
        all.disabled = shown.length === 0;
      }
      bar.querySelectorAll('[data-bulk-needs]').forEach((btn) => { btn.disabled = !sel.some(applies(btn)); });
    }

    all?.addEventListener('change', () => {
      items().forEach((cb) => { cb.checked = all.checked && visible(cb); });
      sync();
    });
    // Shift-click selects or clears all visible rows since the previous click.
    root.addEventListener('click', (e) => {
      const cb = e.target.closest('[data-bulk-item]');
      if (!cb) return;
      const shown = items().filter(visible);
      if (e.shiftKey && last && shown.includes(last)) {
        const [a, b] = [shown.indexOf(last), shown.indexOf(cb)].sort((x, y) => x - y);
        shown.slice(a, b + 1).forEach((el) => { el.checked = cb.checked; });
      }
      last = cb;
      sync();
    });
    root.addEventListener('filter:apply', sync);
    bar.querySelector('[data-bulk-clear]')?.addEventListener('click', () => {
      items().forEach((cb) => { cb.checked = false; });
      sync();
    });
    bar.querySelectorAll('[data-bulk-confirm]').forEach((btn) => btn.addEventListener('click', (e) => {
      if (!window.confirm(t(btn.dataset.bulkConfirm, checked().filter(applies(btn)).length))) e.preventDefault();
    }));
    bar.querySelectorAll('[data-bulk-modal]').forEach((btn) => btn.addEventListener('click', () => {
      const params = new URLSearchParams();
      checked().forEach((cb) => params.append('ids', cb.value));
      loadModal(btn.dataset.bulkModal + '?' + params);
    }));

    // [data-bulk-toggle] shows the checkboxes, which are off until switched
    // on; the choice is kept per list. Its icon shows what a click does.
    const toggle = root.querySelector('[data-bulk-toggle]');
    const storageKey = 'bulk-select:' + location.pathname;
    let on = false;
    const setEnabled = (value) => {
      on = value;
      root.classList.toggle('bulk-off', !on);
      if (!on) items().forEach((cb) => { cb.checked = false; });
      if (toggle) {
        const label = t(on ? 'js.bulk.hide' : 'js.bulk.show');
        toggle.title = label;
        toggle.setAttribute('aria-label', label);
        toggle.setAttribute('aria-pressed', String(on));
      }
      sync();
    };
    try {
      on = localStorage.getItem(storageKey) === 'on';
    } catch (_) { /* storage unavailable */ }
    toggle?.addEventListener('click', () => {
      try {
        localStorage.setItem(storageKey, on ? 'off' : 'on');
      } catch (_) { /* storage unavailable */ }
      setEnabled(!on);
    });
    setEnabled(on);
  }

  // [data-view-tools-toggle] hides the filters, sorting and switches of a
  // list toolbar; the choice is kept per list. An inline script in the
  // toolbar applies the stored state before the first paint.
  function initViewTools(bar) {
    const toggle = bar?.querySelector('[data-view-tools-toggle]');
    if (!toggle) return;
    const storageKey = 'view-tools:' + location.pathname;
    const sync = () => {
      const on = !bar.classList.contains('tools-off');
      const label = t(on ? 'js.filter.tools_hide' : 'js.filter.tools_show');
      toggle.title = label;
      toggle.setAttribute('aria-label', label);
      toggle.setAttribute('aria-pressed', String(on));
    };
    toggle.addEventListener('click', () => {
      const off = bar.classList.toggle('tools-off');
      try {
        localStorage.setItem(storageKey, off ? 'off' : 'on');
      } catch (_) { /* storage unavailable */ }
      sync();
    });
    sync();
  }

  // th[data-sort] makes a table column sortable; clicks cycle ascending,
  // descending and the original order. A cell's data-sort-value replaces its
  // text, data-sort="num" compares numbers and a row's data-sort-group keeps
  // lower groups on top in both directions. Rows with a colspan stay last;
  // [data-list-sep] rows (group headings, separators) are hidden while a
  // column is sorted and return with the original order.
  function initSortable(table, n) {
    const tbody = table.tBodies[0];
    const headers = Array.from(table.querySelectorAll('thead th[data-sort]'));
    if (!tbody || !headers.length) return;
    const all = Array.from(tbody.rows);
    const seps = all.filter((r) => r.hasAttribute('data-list-sep'));
    const rows = all.filter((r) => !seps.includes(r) && !r.querySelector(':scope > td[colspan]'));
    const fixed = all.filter((r) => !rows.includes(r) && !seps.includes(r));
    if (rows.length < 2) return;
    let original = all.filter((r) => !fixed.includes(r));
    table.addEventListener('order:saved', () => {
      original = Array.from(tbody.rows).filter((r) => !fixed.includes(r));
    });
    const storageKey = 'table-sort:' + location.pathname + ':' + n;
    const collator = new Intl.Collator(document.documentElement.lang || undefined, { numeric: true, sensitivity: 'base' });

    const valueOf = (row, col) => {
      const cell = row.cells[col];
      return cell?.dataset.sortValue ?? cell?.textContent.trim().replace(/\s+/g, ' ') ?? '';
    };
    const numOf = (v) => {
      const f = parseFloat(v);
      return isNaN(f) ? -Infinity : f;
    };

    const buttons = headers.map((th) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'table-sort';
      btn.append(...th.childNodes);
      th.append(btn);
      return btn;
    });

    function sort(col, dir) {
      headers.forEach((th, i) => {
        const on = dir && th.cellIndex === col;
        buttons[i].classList.toggle('asc', on && dir === 'asc');
        buttons[i].classList.toggle('desc', on && dir === 'desc');
        if (on) th.setAttribute('aria-sort', dir === 'asc' ? 'ascending' : 'descending');
        else th.removeAttribute('aria-sort');
      });
      let sorted = original;
      if (dir) {
        const num = headers.find((th) => th.cellIndex === col)?.dataset.sort === 'num';
        const sign = dir === 'asc' ? 1 : -1;
        sorted = rows.slice().sort((a, b) => {
          const group = (parseInt(a.dataset.sortGroup, 10) || 0) - (parseInt(b.dataset.sortGroup, 10) || 0);
          if (group) return group;
          const va = valueOf(a, col), vb = valueOf(b, col);
          return sign * (num ? numOf(va) - numOf(vb) : collator.compare(va, vb));
        }).concat(seps);
      }
      table.classList.toggle('list-sorted', !!dir);
      tbody.append(...sorted, ...fixed);
      table.dispatchEvent(new CustomEvent('rows:reorder', { bubbles: true }));
      try {
        if (dir) sessionStorage.setItem(storageKey, JSON.stringify({ col, dir }));
        else sessionStorage.removeItem(storageKey);
      } catch (_) { /* storage unavailable */ }
    }

    headers.forEach((th, i) => buttons[i].addEventListener('click', () => {
      const cur = buttons[i].classList.contains('asc') ? 'asc' : buttons[i].classList.contains('desc') ? 'desc' : '';
      sort(th.cellIndex, cur === '' ? 'asc' : cur === 'asc' ? 'desc' : '');
    }));

    try {
      const saved = JSON.parse(sessionStorage.getItem(storageKey) || 'null');
      if (saved && headers.some((th) => th.cellIndex === saved.col)) sort(saved.col, saved.dir);
    } catch (_) { /* ignore corrupt state */ }
  }

  // table[data-host-order] is a host list in the custom order: rows are moved
  // by their [data-drag-handle] and the new order of the [data-order] rows is
  // posted to the URL. Moving is off while a filter or column sort is active.
  function initHostOrder(table) {
    const url = table?.dataset.hostOrder;
    const tbody = table?.tBodies[0];
    if (!url || !tbody) return;
    const root = table.closest('[data-host-filter]');
    const locked = () => table.classList.contains('list-sorted') || !!root?.classList.contains('filter-active');
    const syncLock = () => {
      const on = locked();
      table.classList.toggle('order-locked', on);
      table.querySelectorAll('[data-drag-handle]').forEach((h) => {
        h.title = t(on ? 'js.sort.drag_locked' : 'js.sort.drag');
      });
    };
    root?.addEventListener('filter:apply', syncLock);
    root?.addEventListener('rows:reorder', syncLock);
    syncLock();

    let dragged = null;
    const clearMarks = () => tbody.querySelectorAll('.drop-before, .drop-after')
      .forEach((tr) => tr.classList.remove('drop-before', 'drop-after'));

    tbody.addEventListener('mousedown', (e) => {
      const tr = e.target.closest('[data-drag-handle]') && e.target.closest('tr[data-order]');
      if (tr && !locked()) tr.draggable = true;
    });
    tbody.addEventListener('mouseup', () => {
      if (!dragged) tbody.querySelectorAll('tr[draggable="true"]').forEach((tr) => { tr.draggable = false; });
    });
    tbody.addEventListener('dragstart', (e) => {
      const tr = e.target.closest?.('tr[data-order]');
      if (!tr || !tr.draggable) return;
      dragged = tr;
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', tr.dataset.order);
      tr.classList.add('dragging');
    });
    const placement = (e) => {
      const target = e.target.closest?.('tr[data-order]');
      if (!dragged || !target || target === dragged || target.parentNode !== tbody) return null;
      const rect = target.getBoundingClientRect();
      return { target, before: e.clientY < rect.top + rect.height / 2 };
    };
    tbody.addEventListener('dragover', (e) => {
      if (!dragged) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = 'move';
      clearMarks();
      const p = placement(e);
      if (p) p.target.classList.add(p.before ? 'drop-before' : 'drop-after');
    });
    tbody.addEventListener('drop', async (e) => {
      if (!dragged) return;
      e.preventDefault();
      const p = placement(e);
      clearMarks();
      if (!p) return;
      p.target[p.before ? 'before' : 'after'](dragged);
      table.dispatchEvent(new CustomEvent('order:saved'));
      table.dispatchEvent(new CustomEvent('rows:reorder', { bubbles: true }));
      const body = new URLSearchParams();
      tbody.querySelectorAll('tr[data-order]').forEach((tr) => body.append('order', tr.dataset.order));
      try {
        const res = await fetch(url, {
          method: 'POST',
          headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': csrf },
          body,
        });
        if (!res.ok) throw new Error(res.statusText);
      } catch (_) {
        window.alert(t('js.sort.save_failed'));
        window.location.reload();
      }
    });
    tbody.addEventListener('dragend', () => {
      clearMarks();
      if (dragged) {
        dragged.classList.remove('dragging');
        dragged.draggable = false;
      }
      dragged = null;
    });
  }

  // Choosing another sort mode drops a column sort of the list, so the
  // groups or separators of the new mode are visible.
  document.querySelectorAll('.host-sort select[name="mode"]').forEach((sel) => sel.addEventListener('change', () => {
    try {
      Object.keys(sessionStorage)
        .filter((k) => k.startsWith('table-sort:' + location.pathname + ':'))
        .forEach((k) => sessionStorage.removeItem(k));
    } catch (_) { /* storage unavailable */ }
  }));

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

  // Highlights the table of contents entry of the section being read.
  function initDocsToc(toc) {
    if (!toc) return;
    const links = [...toc.querySelectorAll('a[href^="#"]')];
    const targets = links.map((a) => document.getElementById(decodeURIComponent(a.hash.slice(1))));
    if (!targets.length || targets.includes(null)) return;
    const update = () => {
      let current = 0;
      targets.forEach((t, i) => { if (t.getBoundingClientRect().top <= 96) current = i; });
      // At the bottom the last sections cannot reach the top: prefer the
      // section from the URL when it is visible, else the last one.
      const root = document.documentElement;
      if (window.innerHeight + window.scrollY >= root.scrollHeight - 2) {
        const hashed = targets.findIndex((t) => '#' + t.id === decodeURIComponent(location.hash));
        const top = hashed >= 0 ? targets[hashed].getBoundingClientRect().top : -1;
        current = top >= 0 && top < window.innerHeight ? hashed : targets.length - 1;
      }
      links.forEach((a, i) => a.classList.toggle('active', i === current));
    };
    window.addEventListener('scroll', update, { passive: true });
    window.addEventListener('hashchange', update);
    update();
  }

  // Searches the docs index that the docs page embeds as JSON, in a modal
  // that also lists the recently opened results.
  function initDocsSearch(box) {
    const Modal = window.tabler?.Modal || window.tabler?.bootstrap?.Modal || window.bootstrap?.Modal;
    if (!box || !Modal) return;
    let index = [];
    try {
      index = JSON.parse(document.getElementById('docs-index')?.textContent || '[]') || [];
    } catch (_) { return; }
    document.body.appendChild(box);
    const dialog = Modal.getOrCreateInstance(box);
    const input = box.querySelector('[data-docs-search]');
    const results = box.querySelector('[data-docs-results]');
    const recentLabel = box.querySelector('[data-docs-recent-label]');
    const hint = box.querySelector('[data-docs-hint]');
    const scroller = box.querySelector('.docs-search-body');
    const root = document.querySelector('[data-docs-search-open]')?.dataset.root || '';
    const norm = (s) => s.toLowerCase();
    const byHref = new Map(index.map((s) => [s.href, s]));

    const recentKey = 'cpm.docs.recent';
    const loadRecent = () => {
      try {
        const list = JSON.parse(localStorage.getItem(recentKey) || '[]');
        return Array.isArray(list) ? list.filter((h) => byHref.has(h)) : [];
      } catch (_) { return []; }
    };
    const saveRecent = (list) => {
      try { localStorage.setItem(recentKey, JSON.stringify(list.slice(0, 7))); } catch (_) { /* private mode */ }
    };
    const remember = (href) => saveRecent([href, ...loadRecent().filter((h) => h !== href)]);
    index.forEach((s) => { s.hay = norm(s.page + ' ' + s.heading + ' ' + s.text); });

    // mark appends text to el with every term wrapped in <mark>.
    const mark = (el, text, terms) => {
      const lower = norm(text);
      let i = 0;
      while (i < text.length) {
        let best = -1, len = 0;
        terms.forEach((t) => {
          const at = lower.indexOf(t, i);
          if (at >= 0 && (best < 0 || at < best)) { best = at; len = t.length; }
        });
        if (best < 0) { el.append(text.slice(i)); break; }
        el.append(text.slice(i, best));
        const m = document.createElement('mark');
        m.textContent = text.slice(best, best + len);
        el.append(m);
        i = best + len;
      }
    };

    const snippet = (text, terms) => {
      const lower = norm(text);
      const at = Math.min(...terms.map((t) => { const i = lower.indexOf(t); return i < 0 ? Infinity : i; }));
      if (!isFinite(at)) return text.slice(0, 80);
      const start = Math.max(0, at - 25);
      return (start > 0 ? '…' : '') + text.slice(start, start + 90) + (start + 90 < text.length ? '…' : '');
    };

    const el = (tag, cls) => { const n = document.createElement(tag); n.className = cls; return n; };
    let items = [];
    let active = -1;

    const select = (i) => {
      active = i;
      items.forEach((item, j) => {
        item.classList.toggle('active', j === i);
        item.setAttribute('aria-selected', j === i ? 'true' : 'false');
      });
      if (items[i]) {
        input.setAttribute('aria-activedescendant', items[i].id);
        // scrollIntoView would also scroll the page behind the modal.
        const view = scroller.getBoundingClientRect();
        const row = items[i].getBoundingClientRect();
        if (row.top < view.top) scroller.scrollTop -= view.top - row.top + 8;
        else if (row.bottom > view.bottom) scroller.scrollTop += row.bottom - view.bottom + 8;
      } else input.removeAttribute('aria-activedescendant');
    };

    const open = (href) => {
      remember(href);
      dialog.hide();
      location.href = href;
    };

    // item builds one result: the section title, the page it is on and,
    // while searching, a snippet with the terms marked.
    const item = (s, terms, removable) => {
      const row = el('div', 'docs-result');
      row.id = 'docs-option-' + items.length;
      row.setAttribute('role', 'option');
      const link = el('a', 'docs-result-link');
      link.href = s.href;
      link.tabIndex = -1;
      const icon = el('i', 'ti icon docs-result-icon ' + (s.heading ? 'ti-hash' : 'ti-file-text'));
      const main = el('span', 'docs-result-main');
      const title = el('span', 'docs-result-title');
      mark(title, s.heading || s.page, terms);
      const path = el('span', 'docs-result-path');
      mark(path, s.heading ? root + ' › ' + s.page : root, terms);
      main.append(title, path);
      if (terms.length) {
        const text = el('span', 'docs-result-text');
        mark(text, snippet(s.text, terms), terms);
        main.append(text);
      }
      link.append(icon, main);
      link.addEventListener('click', (e) => {
        if (e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        open(s.href);
      });
      row.append(link);
      if (removable) {
        const remove = el('button', 'docs-result-remove');
        remove.type = 'button';
        remove.tabIndex = -1;
        remove.setAttribute('aria-label', t('js.docs.remove'));
        remove.title = t('js.docs.remove');
        remove.append(el('i', 'ti ti-x icon'));
        remove.addEventListener('click', () => {
          saveRecent(loadRecent().filter((h) => h !== s.href));
          render();
          input.focus();
        });
        row.append(remove);
      }
      row.addEventListener('mousemove', () => { if (items[active] !== row) select(items.indexOf(row)); });
      items.push(row);
      return row;
    };

    const render = () => {
      const terms = norm(input.value).split(/\s+/).filter(Boolean);
      items = [];
      results.replaceChildren();
      let list;
      if (terms.length) {
        list = index
          .filter((s) => terms.every((t) => s.hay.includes(t)))
          .map((s) => {
            const head = norm(s.page + ' ' + s.heading);
            return { s, score: terms.filter((t) => head.includes(t)).length };
          })
          .sort((a, b) => b.score - a.score)
          .slice(0, 12)
          .map(({ s }) => s);
      } else {
        list = loadRecent().map((h) => byHref.get(h));
      }
      list.forEach((s) => results.append(item(s, terms, !terms.length)));
      recentLabel.hidden = terms.length > 0 || !list.length;
      hint.hidden = list.length > 0;
      hint.textContent = terms.length ? t('js.docs.no_results') : hint.dataset.text;
      select(list.length ? 0 : -1);
    };
    hint.dataset.text = hint.textContent;

    input.addEventListener('input', render);
    input.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        if (items.length) select((active + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length);
      }
      else if (e.key === 'Enter' && items[active]) {
        e.preventDefault();
        open(items[active].querySelector('a').getAttribute('href'));
      }
    });
    box.addEventListener('show.bs.modal', render);
    box.addEventListener('shown.bs.modal', () => { input.focus(); input.select(); });
    document.querySelectorAll('[data-docs-search-open]').forEach((btn) => btn.addEventListener('click', () => dialog.show()));
    document.addEventListener('keydown', (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (box.classList.contains('show')) input.select();
        else dialog.show();
      }
    });
  }

  // Opens images in the docs at full size.
  function initDocsLightbox(box) {
    const Modal = window.tabler?.Modal || window.tabler?.bootstrap?.Modal || window.bootstrap?.Modal;
    if (!box || !Modal) return;
    // A modal inside the page layout can end up below the backdrop.
    document.body.appendChild(box);
    const img = box.querySelector('[data-lightbox-img]');
    const title = box.querySelector('[data-lightbox-title]');
    document.querySelectorAll('.docs img').forEach((el) => {
      el.classList.add('docs-zoom');
      el.tabIndex = 0;
      el.setAttribute('role', 'button');
      const open = () => {
        img.src = el.currentSrc || el.src;
        img.alt = el.alt;
        title.textContent = el.alt;
        Modal.getOrCreateInstance(box).show();
      };
      el.addEventListener('click', open);
      el.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); open(); }
      });
    });
  }

  // Puts a copy button in the top right corner of every code block. The button sits in a
  // wrapper around the <pre> so it stays in place when the block itself scrolls.
  const copySvg = (d) => `<svg class="icon" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="1.75" d="${d}"/></svg>`;
  const copyIcon = copySvg('M8 10a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-8a2 2 0 0 1-2-2zM16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2');
  const doneIcon = copySvg('M5 12l5 5L20 7');
  function initCopyButtons(root) {
    root.querySelectorAll('pre:not(.history-diff)').forEach((pre) => {
      if (pre.closest('.CodeMirror') || pre.parentElement.classList.contains('code-copy')) return;
      const wrap = document.createElement('div');
      wrap.className = 'code-copy';
      pre.before(wrap);
      wrap.appendChild(pre);
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'code-copy-btn';
      btn.title = t('js.copy');
      btn.setAttribute('aria-label', t('js.copy'));
      btn.innerHTML = copyIcon;
      btn.addEventListener('click', async () => {
        const text = pre.textContent;
        try {
          await navigator.clipboard.writeText(text);
        } catch (_) {
          const ta = document.createElement('textarea');
          ta.value = text;
          document.body.appendChild(ta);
          ta.select();
          document.execCommand('copy');
          ta.remove();
        }
        btn.innerHTML = doneIcon;
        btn.title = t('js.copied');
        btn.classList.add('done');
        setTimeout(() => {
          btn.innerHTML = copyIcon;
          btn.title = t('js.copy');
          btn.classList.remove('done');
        }, 2000);
      });
      wrap.appendChild(btn);
    });
  }

  document.addEventListener('change', (e) => {
    if (e.target.matches('[data-submit-on-change]')) e.target.form?.requestSubmit();
  });

  // data-file-into="#id" reads the chosen file as text into that textarea.
  document.addEventListener('change', async (e) => {
    const input = e.target.closest('input[type="file"][data-file-into]');
    const file = input?.files?.[0];
    const target = input && document.querySelector(input.dataset.fileInto);
    if (!file || !target) return;
    target.value = await file.text();
    input.value = '';
  });

  // A certificate stat card toggles the status filter of the table.
  function initCertStats() {
    const certStats = document.querySelectorAll('[data-cert-status]');
    const certStatus = document.querySelector('[data-host-filter] select[data-filter-tag="status"]');
    if (!certStats.length || !certStatus) return;
    const mark = () => certStats.forEach((card) => {
      card.classList.toggle('active', certStatus.value !== '' && card.dataset.certStatus === certStatus.value);
    });
    certStats.forEach((card) => card.addEventListener('click', (e) => {
      e.preventDefault();
      const v = card.dataset.certStatus;
      if (!Array.from(certStatus.options).some((o) => o.value === v)) return;
      certStatus.value = certStatus.value === v ? '' : v;
      certStatus.dispatchEvent(new Event('change'));
    }));
    certStatus.addEventListener('change', mark);
    document.querySelector('[data-host-filter] [data-filter-reset]')?.addEventListener('click', mark);
    mark();
  }

  // The interval field only matters while the up/down checks are on.
  document.querySelectorAll('[data-health-switch]').forEach((sw) => {
    const fields = sw.form?.querySelectorAll('[data-health-interval]') || [];
    sw.addEventListener('change', () => fields.forEach((field) => { field.disabled = !sw.checked; }));
  });

  // On small screens the settings menu is a scrolling row: show the active page.
  document.querySelectorAll('.settings-nav').forEach((nav) => {
    const item = nav.querySelector('.active');
    if (!item || nav.scrollWidth <= nav.clientWidth) return;
    const box = nav.getBoundingClientRect(), rect = item.getBoundingClientRect();
    nav.scrollLeft += rect.left - box.left - (box.width - rect.width) / 2;
  });

  // A [data-desktop-tab] is hidden on phones; when the URL opens it there, the
  // first tab is shown instead.
  document.querySelectorAll('[data-desktop-tab].active').forEach((tab) => {
    if (!tab.offsetParent) tab.closest('.nav').querySelector('[data-bs-toggle="tab"]').click();
  });

  initEditors(document);
  initColorPickers(document);
  initCopyButtons(document);
  syncShowWhen();
  document.querySelectorAll('[data-paginate]').forEach(initPaginate);
  document.querySelectorAll('table:has(th[data-sort])').forEach(initSortable);
  initLogs(document.querySelector('[data-logs]'));
  initHostFilter(document.querySelector('[data-host-filter]'));
  initViewTools(document.querySelector('[data-view-tools]'));
  initHostOrder(document.querySelector('table[data-host-order]'));
  initBulkSelect(document.querySelector('[data-host-filter], [data-bulk-root]'));
  initCertStats();
  initHealth();
  initDocsToc(document.querySelector('[data-docs-toc]'));
  initDocsLightbox(document.getElementById('docs-lightbox'));
  initDocsSearch(document.getElementById('docs-search'));
})();
