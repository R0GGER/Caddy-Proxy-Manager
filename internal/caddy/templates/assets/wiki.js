(function () {
  "use strict";
  var t = CPM.t, el = CPM.el;

  var INDEX_NAMES = ["readme.md", "index.md", "home.md", "readme.markdown", "index.markdown"];
  var TREE_TTL = 5 * 60 * 1000;
  var $ = function (id) { return document.getElementById(id); };

  var pages = []; // [{ path, name }] of every page below "/"

  function isMd(it) { return !it.isDir && (it.ext === "md" || it.ext === "markdown"); }
  function isIndex(name) { return INDEX_NAMES.indexOf(name.toLowerCase()) >= 0; }

  function fileName(path) { return CPM.decode(path.slice(path.lastIndexOf("/") + 1)); }

  function titleOf(path) {
    var name = fileName(path);
    if (isIndex(name)) {
      var parts = CPM.decode(CPM.dirPath(path)).split("/").filter(Boolean);
      return parts.length ? parts[parts.length - 1] : location.host;
    }
    return CPM.stem(name).replace(/[-_]+/g, " ");
  }

  function natural(a, b) { return a.localeCompare(b, undefined, { numeric: true, sensitivity: "base" }); }

  // ---- page tree ----

  function loadTree() {
    var key = "cpm:wiki:" + CPM.version;
    try {
      var cached = JSON.parse(sessionStorage.getItem(key));
      if (cached && cached.pages.length && Date.now() - cached.at < TREE_TTL) return Promise.resolve(cached.pages);
    } catch (e) { /* no cache */ }
    return CPM.crawl("/", isMd, { maxItems: 3000, maxDirs: 400, maxDepth: 10 }).then(function (items) {
      var list = items.map(function (it) { return { path: it.path, name: it.name }; });
      // An empty wiki is usually still being filled; it is not cached.
      if (list.length) {
        try { sessionStorage.setItem(key, JSON.stringify({ at: Date.now(), pages: list })); } catch (e) { /* full */ }
      }
      return list;
    });
  }

  function buildTree(list) {
    var root = { dirs: {}, pages: [], path: "/" };
    list.forEach(function (p) {
      var parts = p.path.split("/").filter(Boolean);
      var node = root, acc = "/";
      for (var i = 0; i < parts.length - 1; i++) {
        acc += parts[i] + "/";
        node = node.dirs[parts[i]] || (node.dirs[parts[i]] = { dirs: {}, pages: [], path: acc });
      }
      node.pages.push(p);
    });
    return root;
  }

  function renderNode(node, current) {
    var ul = el("ul");
    node.pages.slice().sort(function (a, b) {
      if (isIndex(a.name) !== isIndex(b.name)) return isIndex(a.name) ? -1 : 1;
      return natural(a.name, b.name);
    }).forEach(function (p) {
      var label = isIndex(p.name) && node.path !== "/" ? t("wiki.overview") : titleOf(p.path);
      ul.appendChild(el("li", null, el("a", { href: p.path, class: p.path === current ? "is-current" : "", text: label, title: CPM.decode(p.path) })));
    });
    Object.keys(node.dirs).sort(natural).forEach(function (name) {
      var child = node.dirs[name];
      var open = current.indexOf(child.path) === 0;
      ul.appendChild(el("li", null, el("details", { open: open }, [
        el("summary", { text: CPM.decode(name) }),
        renderNode(child, current)
      ])));
    });
    return ul;
  }

  function renderSidebar(current) {
    var side = $("sidebar");
    side.textContent = "";
    if (!pages.length) {
      side.appendChild(el("p", { class: "note", text: t("wiki.no_pages") }));
      return;
    }
    side.appendChild(renderNode(buildTree(pages), current));
    var cur = side.querySelector("a.is-current");
    if (cur) cur.scrollIntoView({ block: "nearest" });
  }

  // ---- search ----

  var SEARCH_MAX_PAGES = 500;
  var SEARCH_MAX_CHARS = 200000;
  var texts = {}; // path -> plain text of the page, for full text search
  var indexing = null;

  function plainText(md) {
    return md
      .replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n?/, "")
      .replace(/^\s*(```|~~~).*$/gm, " ")
      .replace(/<[^>]+>/g, " ")
      .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
      .replace(/^\s{0,3}(#{1,6}|>|[-*+]|\d+\.)\s+/gm, "")
      .replace(/[*_`~|]+/g, " ")
      .replace(/\s+/g, " ")
      .trim();
  }

  // indexText fetches every page once per session, a few at a time.
  function indexText(onProgress) {
    if (indexing) return indexing;
    var key = "cpm:wiki:text:" + CPM.version;
    try {
      var cached = JSON.parse(sessionStorage.getItem(key));
      if (cached && Date.now() - cached.at < TREE_TTL) { texts = cached.texts; return (indexing = Promise.resolve()); }
    } catch (e) { /* no cache */ }
    var queue = pages.slice(0, SEARCH_MAX_PAGES).map(function (p) { return p.path; });
    var done = 0;
    function worker() {
      var path = queue.shift();
      if (!path) return Promise.resolve();
      return fetch(path, { headers: { Accept: "text/markdown, text/plain, */*" } })
        .then(function (r) { return r.ok ? r.arrayBuffer() : null; })
        .then(function (buf) { if (buf) texts[path] = plainText(CPM.decodeText(buf)).slice(0, SEARCH_MAX_CHARS); })
        .catch(function () {})
        .then(function () { if (++done % 20 === 0) onProgress(); return worker(); });
    }
    var workers = [];
    for (var i = 0; i < 6; i++) workers.push(worker());
    indexing = Promise.all(workers).then(function () {
      try { sessionStorage.setItem(key, JSON.stringify({ at: Date.now(), texts: texts })); } catch (e) { /* full */ }
    });
    return indexing;
  }

  // highlight returns text as nodes, with each search term in a <mark>.
  function highlight(text, terms) {
    var re = new RegExp("(" + terms.map(function (s) { return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"); }).join("|") + ")", "gi");
    return text.split(re).map(function (part, i) { return i % 2 ? el("mark", { text: part }) : part; });
  }

  function snippet(text, terms) {
    var lower = text.toLowerCase();
    var at = -1;
    terms.some(function (term) { at = lower.indexOf(term); return at >= 0; });
    if (at < 0) return null;
    var start = Math.max(0, at - 50), end = Math.min(text.length, at + 110);
    if (start > 0) { var sp = text.indexOf(" ", start); if (sp >= 0 && sp < at) start = sp + 1; }
    return (start > 0 ? "\u2026" : "") + text.slice(start, end) + (end < text.length ? "\u2026" : "");
  }

  function setupSearch(input) {
    var results = el("ul", { class: "results cpm-hidden", role: "listbox" });
    input.parentNode.appendChild(results);
    var active = -1;

    function render() {
      var raw = input.value.trim();
      var q = raw.toLowerCase();
      results.textContent = "";
      active = -1;
      if (!q) { results.classList.add("cpm-hidden"); return; }
      var terms = q.split(/\s+/);
      var hits = [];
      pages.forEach(function (p) {
        var title = titleOf(p.path);
        var name = (title + " " + CPM.decode(p.path)).toLowerCase();
        var body = texts[p.path] || "";
        var lowerBody = body.toLowerCase();
        var all = terms.every(function (term) { return name.indexOf(term) >= 0 || lowerBody.indexOf(term) >= 0; });
        if (!all) return;
        var inTitle = terms.every(function (term) { return name.indexOf(term) >= 0; });
        var score = inTitle ? 1000 + (title.toLowerCase().indexOf(terms[0]) === 0 ? 500 : 0) : lowerBody.split(terms[0]).length - 1;
        hits.push({ page: p, title: title, score: score, text: inTitle ? null : snippet(body, terms) });
      });
      hits.sort(function (a, b) { return b.score - a.score || natural(a.page.path, b.page.path); });
      hits = hits.slice(0, 30);
      var busy = indexing && !indexing.done;
      if (!hits.length && !busy) results.appendChild(el("li", { class: "cpm-msg", text: t("wiki.no_results") }));
      hits.forEach(function (h) {
        var href = h.page.path + (h.text ? "#:~:text=" + encodeURIComponent(raw.split(/\s+/)[0]) : "");
        results.appendChild(el("li", null, el("a", { href: href }, [
          el("span", null, highlight(h.title, terms)),
          h.text ? el("span", { class: "snippet" }, highlight(h.text, terms)) : null,
          el("small", { text: CPM.decode(h.page.path) })
        ])));
      });
      if (busy) results.appendChild(el("li", { class: "cpm-msg searching", text: t("wiki.indexing") }));
      results.classList.remove("cpm-hidden");
    }

    function startIndex() {
      if (indexing || !pages.length) return;
      indexText(function () { if (input.value.trim()) render(); }).then(function () {
        indexing.done = true;
        if (input.value.trim()) render();
      });
    }

    function move(d) {
      var links = results.querySelectorAll("a");
      if (!links.length) return;
      if (active >= 0) links[active].classList.remove("is-active");
      active = (active + d + links.length) % links.length;
      links[active].classList.add("is-active");
      links[active].scrollIntoView({ block: "nearest" });
    }

    input.addEventListener("input", function () { startIndex(); render(); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown") { e.preventDefault(); move(1); }
      else if (e.key === "ArrowUp") { e.preventDefault(); move(-1); }
      else if (e.key === "Enter") {
        var links = results.querySelectorAll("a");
        var target = links[active >= 0 ? active : 0];
        if (target) location.href = target.href;
      } else if (e.key === "Escape") { input.value = ""; render(); input.blur(); }
    });
    document.addEventListener("click", function (e) { if (!input.parentNode.contains(e.target)) results.classList.add("cpm-hidden"); });
    input.addEventListener("focus", function () { startIndex(); if (input.value) render(); });
    document.addEventListener("keydown", function (e) {
      if (e.key === "/" && document.activeElement !== input && !/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName)) {
        e.preventDefault();
        input.focus();
      }
    });
  }

  // ---- rendering ----

  function slug(text, used) {
    var base = text.toLowerCase().trim().replace(/[^\p{L}\p{N}\s-]/gu, "").replace(/\s+/g, "-") || "section";
    var s = base, n = 1;
    while (used[s]) s = base + "-" + (n++);
    used[s] = true;
    return s;
  }

  function frontMatter(text) {
    var m = /^---\r?\n([\s\S]*?)\r?\n---\r?\n?/.exec(text);
    if (!m) return { body: text, title: "" };
    var title = /^title:\s*(.+)$/m.exec(m[1]);
    return { body: text.slice(m[0].length), title: title ? title[1].trim().replace(/^["']|["']$/g, "") : "" };
  }

  function renderMarkdown(text, path) {
    var article = $("article");
    var fm = frontMatter(text);
    var parse = window.marked.parse || window.marked.marked;
    var html = parse(fm.body, { gfm: true });
    article.innerHTML = window.DOMPurify.sanitize(html);

    if (fm.title && !article.querySelector("h1")) article.insertBefore(el("h1", { text: fm.title }), article.firstChild);
    var h1 = article.querySelector("h1");
    var title = fm.title || (h1 ? h1.textContent : titleOf(path));
    document.title = title + " - " + location.host;

    var used = {};
    var toc = [];
    article.querySelectorAll("h1, h2, h3, h4").forEach(function (h) {
      if (!h.id) h.id = slug(h.textContent, used);
      if (h.tagName === "H2" || h.tagName === "H3") {
        toc.push({ id: h.id, text: h.textContent, level: h.tagName === "H2" ? 2 : 3 });
        h.appendChild(el("a", { class: "anchor", href: "#" + h.id, "aria-hidden": "true", text: "#" }));
      }
    });
    article.querySelectorAll("a[href]").forEach(function (a) {
      var url;
      try { url = new URL(a.getAttribute("href"), location.href); } catch (e) { return; }
      if (url.origin !== location.origin) {
        a.target = "_blank";
        a.rel = "noopener noreferrer";
      }
    });
    if (window.hljs) {
      window.hljs.configure({ ignoreUnescapedHTML: true });
      article.querySelectorAll("pre code").forEach(function (c) {
        try { window.hljs.highlightElement(c); } catch (e) { /* unknown language */ }
      });
    }
    renderToc(toc);
    if (location.hash) {
      var target = document.getElementById(decodeURIComponent(location.hash.slice(1)));
      if (target) target.scrollIntoView();
    }
  }

  function renderToc(items) {
    var box = $("toc");
    box.textContent = "";
    if (items.length < 2) return;
    box.appendChild(el("h2", { text: t("wiki.contents") }));
    box.appendChild(el("ul", null, items.map(function (it) {
      return el("li", { class: "lvl-" + it.level }, el("a", { href: "#" + it.id, text: it.text }));
    })));
  }

  function renderListing(dir, items) {
    var article = $("article");
    article.textContent = "";
    var parts = CPM.decode(dir).split("/").filter(Boolean);
    article.appendChild(el("h1", { text: parts.length ? parts[parts.length - 1] : location.host }));
    var dirs = items.filter(function (it) { return it.isDir; });
    var mds = items.filter(isMd);
    var others = items.filter(function (it) { return !it.isDir && !isMd(it); });
    if (!items.length) return article.appendChild(el("p", { class: "cpm-msg", text: t("common.empty") }));
    if (dirs.length || mds.length) {
      article.appendChild(el("ul", { class: "cpm-list" }, dirs.concat(mds).map(function (it) {
        var row = CPM.fileRow(it, it.isDir ? "dir" : "doc");
        if (!it.isDir) row.querySelector(".cpm-name span:nth-child(2)").textContent = titleOf(it.path);
        return row;
      })));
    }
    if (others.length) {
      article.appendChild(el("h2", { class: "cpm-section-title", text: t("common.other_files") }));
      article.appendChild(el("ul", { class: "cpm-list" }, others.map(function (f) { return CPM.fileRow(f, "file"); })));
    }
    renderToc([]);
  }

  // source is the markdown of the page shown, for the export button.
  var source = null;

  function loadPage(path) {
    return fetch(path, { headers: { Accept: "text/markdown, text/plain, */*" }, cache: "no-cache" }).then(function (r) {
      if (!r.ok) throw new Error(r.status === 404 ? t("wiki.not_found") : r.status + " " + r.statusText);
      return r.arrayBuffer();
    }).then(function (buf) {
      var text = CPM.decodeText(buf);
      renderMarkdown(text, path);
      source = { name: CPM.decode(path.slice(path.lastIndexOf("/") + 1)), text: text };
      $("export-md").disabled = false;
    });
  }

  // A plain link to the .md file would be answered with this page, so the
  // download is made from the text already fetched.
  function exportMarkdown() {
    if (!source) return;
    var url = URL.createObjectURL(new Blob([source.text], { type: "text/markdown;charset=utf-8" }));
    var a = el("a", { href: url, download: source.name });
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
  }

  // The print dialog doubles as PDF export; its suggested file name is the
  // document title, so the host suffix is left off while printing.
  function print() {
    var title = document.title;
    var h1 = $("article").querySelector("h1");
    document.title = h1 ? h1.textContent.replace(/#$/, "").trim() : title;
    window.addEventListener("afterprint", function restore() {
      document.title = title;
      window.removeEventListener("afterprint", restore);
    });
    window.print();
  }

  function actions() {
    var icon = function (d) {
      return '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">' + d + "</svg>";
    };
    var button = function (id, svg, label, title, onclick) {
      var b = el("button", { type: "button", id: id, class: "action", title: title, onclick: onclick });
      b.innerHTML = icon(svg);
      b.appendChild(el("span", { text: label }));
      return b;
    };
    var printer = '<path d="M17 17h2a2 2 0 0 0 2 -2v-4a2 2 0 0 0 -2 -2h-14a2 2 0 0 0 -2 2v4a2 2 0 0 0 2 2h2"/><path d="M17 9v-4a2 2 0 0 0 -2 -2h-6a2 2 0 0 0 -2 2v4"/><path d="M7 13m0 2a2 2 0 0 1 2 -2h6a2 2 0 0 1 2 2v4a2 2 0 0 1 -2 2h-6a2 2 0 0 1 -2 -2z"/>';
    var download = '<path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2 -2v-2"/><path d="M7 11l5 5l5 -5"/><path d="M12 4l0 12"/>';
    var md = button("export-md", download, t("wiki.export_md"), t("wiki.export_md_hint"), exportMarkdown);
    md.disabled = true;
    return el("div", { class: "actions" }, [
      button("print", printer, t("wiki.print"), t("wiki.export_pdf_hint"), print),
      md
    ]);
  }

  CPM.ready(function () {
    var path = location.pathname;
    var isPage = /\.(md|markdown)$/i.test(path);
    var dir = CPM.dirPath(path);
    var search = el("input", { type: "search", placeholder: t("wiki.search"), "aria-label": t("wiki.search") });
    var menu = el("button", { type: "button", class: "menu-toggle", text: "\u2630", "aria-label": t("wiki.menu"), onclick: function () { document.body.classList.toggle("menu-open"); } });
    CPM.header(dir, [menu, actions(), el("div", { class: "search" }, search)]);
    setupSearch(search);

    var article = $("article");
    CPM.message(article, t("common.loading"));
    var current = path;
    var content = isPage
      ? loadPage(path)
      : CPM.list(dir).then(function (items) {
        var index = null;
        INDEX_NAMES.some(function (n) {
          index = items.filter(function (it) { return !it.isDir && it.name.toLowerCase() === n; })[0] || null;
          return !!index;
        });
        if (index) {
          current = index.path;
          return loadPage(index.path);
        }
        renderListing(dir, items);
      });
    content.catch(function (e) { CPM.message(article, e.message, "error"); });

    loadTree().then(function (list) {
      pages = list;
      return content.catch(function () {});
    }).then(function () { renderSidebar(current); }).catch(function () { renderSidebar(current); });
  });
})();
