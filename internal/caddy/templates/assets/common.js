// Shared helpers of the CPM file server templates. The pages are served for
// browser page loads of a directory; the listing itself comes from Caddy's
// browse as JSON. File names come from users, so they are only ever set as
// text, never as HTML.
(function () {
  "use strict";

  var messages = {};

  function t(key) {
    var msg = Object.prototype.hasOwnProperty.call(messages, key) ? messages[key] : key;
    for (var i = 1; i < arguments.length; i++) {
      msg = msg.split("{" + (i - 1) + "}").join(String(arguments[i]));
    }
    return msg;
  }

  function language() {
    var langs = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language || "en"];
    var supported = ["en", "nl", "de", "fr", "es", "it", "pl", "sv", "nb"];
    for (var i = 0; i < langs.length; i++) {
      var base = String(langs[i]).toLowerCase().split("-")[0];
      if (base === "no" || base === "nn") base = "nb";
      if (supported.indexOf(base) >= 0) return base;
    }
    return "en";
  }

  function loadMessages() {
    var lang = language();
    document.documentElement.lang = lang;
    return fetch("/.cpm/i18n/" + lang + ".json?v=" + CPM.version)
      .then(function (r) { return r.ok ? r.json() : {}; })
      .catch(function () { return {}; })
      .then(function (m) { messages = m || {}; });
  }

  // el builds an element: attrs are properties (on* get listeners), children
  // are nodes or strings (as text).
  function el(tag, attrs, children) {
    var node = document.createElement(tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        var v = attrs[k];
        if (v === undefined || v === null || v === false) return;
        if (k.slice(0, 2) === "on" && typeof v === "function") node.addEventListener(k.slice(2), v);
        else if (k === "class") node.className = v;
        else if (k === "text") node.textContent = v;
        else if (k === "dataset") Object.keys(v).forEach(function (d) { node.dataset[d] = v[d]; });
        else if (k in node && typeof v !== "string") node[k] = v;
        else node.setAttribute(k, v === true ? "" : v);
      });
    }
    [].concat(children || []).forEach(function (c) {
      if (c === null || c === undefined || c === false) return;
      node.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    });
    return node;
  }

  function ext(name) {
    var i = name.lastIndexOf(".");
    return i > 0 ? name.slice(i + 1).toLowerCase() : "";
  }

  function stem(name) {
    var i = name.lastIndexOf(".");
    return i > 0 ? name.slice(0, i) : name;
  }

  // dirPath is the directory of the current page, encoded, ending in "/".
  function dirPath(p) {
    p = p || location.pathname;
    return p.slice(0, p.lastIndexOf("/") + 1);
  }

  function decode(p) {
    try { return decodeURIComponent(p); } catch (e) { return p; }
  }

  // list reads a directory listing. dir is an encoded path ending in "/"; the
  // query of the page (sort, order, limit) is passed on for the current dir.
  function list(dir) {
    var query = dir === dirPath() ? location.search : "";
    return fetch(dir + query, { headers: { Accept: "application/json" }, cache: "no-cache" }).then(function (r) {
      if (!r.ok) throw new Error(r.status + " " + r.statusText);
      return r.json();
    }).then(function (items) {
      return (items || []).map(function (it) {
        var isDir = !!it.is_dir;
        var name = String(it.name || "").replace(/\/$/, "");
        var url = new URL(it.url || encodeURIComponent(name) + (isDir ? "/" : ""), location.origin + dir);
        return {
          name: name,
          isDir: isDir,
          size: it.size || 0,
          mtime: it.mod_time ? new Date(it.mod_time) : null,
          path: url.pathname + (isDir && !/\/$/.test(url.pathname) ? "/" : ""),
          ext: isDir ? "" : ext(name),
          dir: dir
        };
      }).sort(function (a, b) {
        if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
        return 0;
      });
    });
  }

  // crawl lists dir and its subdirectories breadth first and returns the
  // files for which accept returns true.
  function crawl(dir, accept, opts) {
    opts = opts || {};
    var maxDepth = opts.maxDepth === undefined ? 8 : opts.maxDepth;
    var maxItems = opts.maxItems || 2000;
    var maxDirs = opts.maxDirs || 500;
    var out = [];
    var queue = [{ dir: dir, depth: 0 }];
    var seen = 0;
    function next() {
      if (!queue.length || out.length >= maxItems || seen >= maxDirs) return Promise.resolve(out.slice(0, maxItems));
      var cur = queue.shift();
      seen++;
      return list(cur.dir).then(function (items) {
        items.forEach(function (it) {
          if (it.isDir) {
            if (cur.depth < maxDepth) queue.push({ dir: it.path, depth: cur.depth + 1 });
          } else if (accept(it)) {
            out.push(it);
          }
        });
      }).catch(function () {}).then(next);
    }
    return next();
  }

  // Hash state: "#file=a.mp4&t=3" style key/value pairs.
  var hash = {
    get: function (key) {
      return new URLSearchParams(location.hash.slice(1)).get(key);
    },
    set: function (values, replace) {
      var p = new URLSearchParams(location.hash.slice(1));
      Object.keys(values).forEach(function (k) {
        if (values[k] === null || values[k] === undefined || values[k] === "") p.delete(k);
        else p.set(k, values[k]);
      });
      var s = p.toString();
      var url = location.pathname + location.search + (s ? "#" + s : "");
      if (replace) history.replaceState(null, "", url);
      else history.pushState(null, "", url);
    }
  };

  function formatSize(n) {
    if (!n) return "0 B";
    var units = ["B", "KB", "MB", "GB", "TB"];
    var i = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
    var v = n / Math.pow(1024, i);
    return (i === 0 ? v : v.toFixed(v < 10 ? 1 : 0)) + " " + units[i];
  }

  function formatDate(d) {
    if (!d || isNaN(d)) return "";
    return d.toLocaleString(document.documentElement.lang || undefined, { dateStyle: "medium", timeStyle: "short" });
  }

  // header renders the site name and the breadcrumbs of dir (encoded).
  function header(dir, extra) {
    var bar = document.getElementById("cpm-header");
    if (!bar) return;
    bar.textContent = "";
    var crumbs = el("h1", { class: "cpm-crumbs" });
    var parts = dir.split("/").filter(Boolean);
    crumbs.appendChild(el("a", { href: "/", text: location.host }));
    crumbs.appendChild(document.createTextNode("/"));
    var acc = "/";
    parts.forEach(function (part) {
      acc += part + "/";
      crumbs.appendChild(el("a", { href: acc, text: decode(part) }));
      crumbs.appendChild(document.createTextNode("/"));
    });
    var title = el("nav", { class: "cpm-header-title", "aria-label": t("common.path") }, [
      el("div", { class: "cpm-header-label", text: t("common.path") }),
      crumbs
    ]);
    var inner = el("div", { class: "cpm-header-inner" }, [title, extra ? el("div", { class: "cpm-header-extra" }, extra) : null]);
    bar.appendChild(inner);
    account(inner);
    var name = parts.length ? decode(parts[parts.length - 1]) : location.host;
    document.title = name + " - " + location.host;
  }

  // Tabler icons, as in Caddy's own browse page.
  var ICONS = {
    dir: { fill: true, d: ["M9 3a1 1 0 0 1 .608 .206l.1 .087l2.706 2.707h6.586a3 3 0 0 1 2.995 2.824l.005 .176v8a3 3 0 0 1 -2.824 2.995l-.176 .005h-14a3 3 0 0 1 -2.995 -2.824l-.005 -.176v-11a3 3 0 0 1 2.824 -2.995l.176 -.005h4z"] },
    doc: { d: ["M14 3v4a1 1 0 0 0 1 1h4", "M17 21h-10a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2h7l5 5v11a2 2 0 0 1 -2 2z", "M9 9l1 0", "M9 13l6 0", "M9 17l6 0"] },
    file: { d: ["M14 3v4a1 1 0 0 0 1 1h4", "M17 21h-10a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2h7l5 5v11a2 2 0 0 1 -2 2z"] },
    user: { d: ["M8 7a4 4 0 1 0 8 0a4 4 0 0 0 -8 0", "M6 21v-2a4 4 0 0 1 4 -4h4a4 4 0 0 1 4 4v2"] },
    key: { d: ["M16.555 3.843l3.602 3.602a2.877 2.877 0 0 1 0 4.069l-2.643 2.643a2.877 2.877 0 0 1 -4.069 0l-.301 -.301l-6.558 6.558a2 2 0 0 1 -1.239 .578l-.175 .008h-1.172a1 1 0 0 1 -.993 -.883l-.007 -.117v-1.172a2 2 0 0 1 .467 -1.284l.119 -.13l.414 -.414h2v-2h2v-2l2.144 -2.144l-.301 -.301a2.877 2.877 0 0 1 0 -4.069l2.643 -2.643a2.877 2.877 0 0 1 4.069 0z", "M15 9h.01"] },
    logout: { d: ["M14 8v-2a2 2 0 0 0 -2 -2h-7a2 2 0 0 0 -2 2v12a2 2 0 0 0 2 2h7a2 2 0 0 0 2 -2v-2", "M9 12h12l-3 -3", "M18 15l3 -3"] }
  };

  function icon(kind) {
    var def = ICONS[kind] || ICONS.file;
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("class", "cpm-icon is-" + (ICONS[kind] ? kind : "file"));
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("fill", def.fill ? "currentColor" : "none");
    svg.setAttribute("stroke", def.fill ? "none" : "currentColor");
    svg.setAttribute("stroke-width", "2");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    def.d.forEach(function (d) {
      var p = document.createElementNS(ns, "path");
      p.setAttribute("d", d);
      svg.appendChild(p);
    });
    return svg;
  }

  // fileRow is a list entry; onOpen replaces the default navigation.
  function fileRow(item, kind, onOpen) {
    var link = el("a", { class: "cpm-name", href: item.path, title: item.name }, [icon(item.isDir ? "dir" : kind), el("span", { text: item.name })]);
    if (onOpen) link.addEventListener("click", function (e) {
      if (e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
      e.preventDefault();
      onOpen(item);
    });
    return el("li", { class: "cpm-row" + (item.isDir ? " is-dir" : ""), dataset: { path: item.path } }, [
      link,
      el("span", { class: "cpm-size", text: item.isDir ? "" : formatSize(item.size) }),
      el("span", { class: "cpm-date", text: formatDate(item.mtime) })
    ]);
  }

  function message(target, text, kind) {
    target.textContent = "";
    target.appendChild(el("p", { class: "cpm-msg" + (kind ? " is-" + kind : ""), text: text }));
  }

  // decodeText reads text files: UTF-8, or Windows-1252 when
  // the bytes are not valid UTF-8.
  function decodeText(buf) {
    try {
      return new TextDecoder("utf-8", { fatal: true }).decode(buf).replace(/^\uFEFF/, "");
    } catch (e) {
      return new TextDecoder("windows-1252").decode(buf);
    }
  }

  function store(key, value) {
    try {
      if (value === undefined) return JSON.parse(localStorage.getItem("cpm:" + key));
      localStorage.setItem("cpm:" + key, JSON.stringify(value));
    } catch (e) { return null; }
  }

  function footer() {
    var external = { target: "_blank", rel: "noopener noreferrer" };
    document.body.appendChild(el("footer", { id: "cpm-footer" }, [
      el("span", { text: t("common.served_with") }),
      el("a", Object.assign({ href: "https://caddyproxymanager.net" }, external), [
        el("img", { src: "/.cpm/logo.svg?v=" + CPM.version, alt: "" }),
        el("span", { text: "Caddy Proxy Manager" })
      ])
    ]));
  }

  // whoami asks once who is logged in. Only hosts behind a login of CPM
  // answer /.cpm-access/me; elsewhere it is a missing file.
  var mePromise = null;
  function whoami() {
    if (!mePromise) {
      mePromise = fetch("/.cpm-access/me", { cache: "no-store", credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.json() : {}; })
        .catch(function () { return {}; })
        .then(function (me) { return me || {}; });
    }
    return mePromise;
  }

  function localURL(u) {
    return typeof u === "string" && u.charAt(0) === "/" && u.charAt(1) !== "/" ? u : "";
  }
  // account adds the menu of the logged in visitor to the header.
  function account(inner) {
    whoami().then(function (me) {
      var items = [];
      var pw = localURL(me.password_url), out = localURL(me.logout_url);
      if (pw) items.push(el("a", { class: "cpm-menu-item", href: pw, role: "menuitem" }, [icon("key"), el("span", { text: t("common.change_password") })]));
      if (out) items.push(el("a", { class: "cpm-menu-item", href: out, role: "menuitem" }, [icon("logout"), el("span", { text: t("common.log_out") })]));
      if (!items.length || !inner.isConnected) return;
      var menu = el("div", { class: "cpm-menu cpm-hidden", role: "menu" }, items);
      var btn = el("button", { type: "button", class: "cpm-account-btn", "aria-haspopup": "menu", "aria-expanded": "false", title: me.name || t("common.account") }, [
        icon("user"),
        me.name ? el("span", { class: "cpm-account-name", text: me.name }) : null
      ]);
      btn.addEventListener("click", function () {
        var open = menu.classList.contains("cpm-hidden");
        menu.classList.toggle("cpm-hidden", !open);
        btn.setAttribute("aria-expanded", open ? "true" : "false");
      });
      inner.appendChild(el("div", { class: "cpm-account" }, [btn, menu]));
    });
  }

  // closeMenus closes the open menus that do not contain target.
  function closeMenus(target) {
    [].forEach.call(document.querySelectorAll(".cpm-account"), function (wrap) {
      if (target && wrap.contains(target)) return;
      wrap.querySelector(".cpm-menu").classList.add("cpm-hidden");
      wrap.querySelector("button").setAttribute("aria-expanded", "false");
    });
  }
  document.addEventListener("click", function (e) { closeMenus(e.target); });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") closeMenus(null); });

  var script = document.currentScript;
  var CPM = window.CPM = {
    version: (script && new URL(script.src).searchParams.get("v")) || "",
    t: t,
    el: el,
    ext: ext,
    stem: stem,
    decode: decode,
    dirPath: dirPath,
    list: list,
    crawl: crawl,
    hash: hash,
    header: header,
    account: account,
    loadMessages: loadMessages,
    icon: icon,
    fileRow: fileRow,
    message: message,
    formatSize: formatSize,
    formatDate: formatDate,
    decodeText: decodeText,
    store: store,
    types: {
      image: ["jpg", "jpeg", "png", "gif", "webp", "avif", "bmp", "svg"]
    },
    ready: function (fn) {
      var go = function () { loadMessages().then(function () { footer(); fn(); }); };
      if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", go);
      else go();
    }
  };
})();
