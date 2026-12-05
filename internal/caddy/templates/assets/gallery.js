(function () {
  "use strict";
  var t = CPM.t, el = CPM.el;

  var GALLERY_VIDEO = ["mp4", "webm", "m4v", "mov"];
  var $ = function (id) { return document.getElementById(id); };

  var media = [];
  var index = -1;
  var slideshow = null;
  var interval = Number(CPM.store("gallery.interval")) || 5;
  var showInfo = !!CPM.store("gallery.info");
  var exifrLoading = null;

  function isImage(it) { return !it.isDir && CPM.types.image.indexOf(it.ext) >= 0; }
  function isVideo(it) { return !it.isDir && GALLERY_VIDEO.indexOf(it.ext) >= 0; }

  function loadExifr() {
    if (window.exifr) return Promise.resolve(window.exifr);
    if (!exifrLoading) {
      exifrLoading = new Promise(function (resolve, reject) {
        var s = el("script", { src: "/.cpm/vendor/exifr/lite.umd.js?v=" + CPM.version });
        s.onload = function () { resolve(window.exifr); };
        s.onerror = reject;
        document.head.appendChild(s);
      });
    }
    return exifrLoading;
  }

  function fraction(v) {
    if (!v) return "";
    return v >= 1 ? v + " s" : "1/" + Math.round(1 / v) + " s";
  }

  function renderInfo(item, node) {
    var box = $("lb-info");
    box.textContent = "";
    var rows = [[t("gallery.name"), item.name], [t("gallery.size"), CPM.formatSize(item.size)], [t("gallery.modified"), CPM.formatDate(item.mtime)]];
    if (node && node.naturalWidth) rows.push([t("gallery.dimensions"), node.naturalWidth + " \u00D7 " + node.naturalHeight]);
    if (node && node.videoWidth) rows.push([t("gallery.dimensions"), node.videoWidth + " \u00D7 " + node.videoHeight]);
    var dl = el("dl");
    function draw() {
      dl.textContent = "";
      rows.forEach(function (r) {
        if (!r[1]) return;
        dl.appendChild(el("dt", { text: r[0] }));
        dl.appendChild(el("dd", { text: String(r[1]) }));
      });
    }
    draw();
    box.appendChild(el("h3", { text: t("gallery.info"), style: "margin-top:0" }));
    box.appendChild(dl);
    if (!isImage(item) || ["jpg", "jpeg", "tif", "tiff", "heic", "avif", "png", "webp"].indexOf(item.ext) < 0) return;
    loadExifr().then(function (exifr) {
      return exifr.parse(item.path, ["DateTimeOriginal", "Make", "Model", "LensModel", "FNumber", "ExposureTime", "ISO", "FocalLength", "latitude", "longitude"]);
    }).then(function (x) {
      if (!x || media[index] !== item) return;
      var camera = [x.Make, x.Model].filter(Boolean).join(" ");
      if (x.Make && x.Model && String(x.Model).indexOf(x.Make) === 0) camera = x.Model;
      rows.push([t("gallery.taken"), x.DateTimeOriginal ? CPM.formatDate(new Date(x.DateTimeOriginal)) : ""]);
      rows.push([t("gallery.camera"), camera]);
      rows.push([t("gallery.lens"), x.LensModel]);
      rows.push([t("gallery.exposure"), [x.FNumber ? "f/" + x.FNumber : "", fraction(x.ExposureTime), x.ISO ? "ISO " + x.ISO : "", x.FocalLength ? x.FocalLength + " mm" : ""].filter(Boolean).join("  \u00B7  ")]);
      if (typeof x.latitude === "number" && typeof x.longitude === "number") {
        rows.push([t("gallery.location"), x.latitude.toFixed(5) + ", " + x.longitude.toFixed(5)]);
      }
      draw();
    }).catch(function () {});
  }

  function stopSlideshow() {
    if (slideshow !== null) clearTimeout(slideshow);
    slideshow = null;
    updateSlideshowButton();
  }

  function scheduleSlide() {
    if (slideshow === null) return;
    clearTimeout(slideshow);
    var item = media[index];
    if (item && isVideo(item)) {
      slideshow = 0; // the video's ended event moves on
      return;
    }
    slideshow = setTimeout(function () { show(index + 1 < media.length ? index + 1 : 0); }, interval * 1000);
  }

  function updateSlideshowButton() {
    var b = $("lb-slideshow");
    b.textContent = slideshow === null ? "\u25B6 " + t("gallery.slideshow") : "\u23F8 " + t("gallery.pause");
    b.setAttribute("aria-pressed", String(slideshow !== null));
  }

  function startSlideshow() {
    if (!media.length) return;
    if (index < 0) show(0);
    slideshow = 0;
    updateSlideshowButton();
    scheduleSlide();
  }

  function show(i, fromHistory) {
    if (!media.length) return;
    index = (i + media.length) % media.length;
    var item = media[index];
    var box = $("lightbox");
    var stage = $("lb-stage");
    box.classList.remove("cpm-hidden");
    document.body.style.overflow = "hidden";
    stage.textContent = "";
    var node;
    if (isVideo(item)) {
      node = el("video", { src: item.path, controls: true, autoplay: true, playsInline: true, muted: slideshow !== null });
      node.addEventListener("ended", function () { if (slideshow !== null) show(index + 1); });
      node.addEventListener("loadedmetadata", function () { if (showInfo) renderInfo(item, node); });
    } else {
      node = el("img", { src: item.path, alt: item.name });
      node.addEventListener("load", function () { if (showInfo) renderInfo(item, node); });
      var nextItem = media[(index + 1) % media.length];
      if (nextItem && isImage(nextItem)) new Image().src = nextItem.path;
    }
    stage.appendChild(node);
    $("lb-title").textContent = item.name;
    $("lb-count").textContent = (index + 1) + " / " + media.length;
    $("lb-download").href = item.path;
    $("lb-download").setAttribute("download", item.name);
    $("lb-info").classList.toggle("cpm-hidden", !showInfo);
    if (showInfo) renderInfo(item, null);
    if (!fromHistory) CPM.hash.set({ file: item.name }, $("lightbox").dataset.open === "1");
    box.dataset.open = "1";
    scheduleSlide();
  }

  function close(fromHistory) {
    stopSlideshow();
    $("lb-stage").textContent = "";
    $("lightbox").classList.add("cpm-hidden");
    $("lightbox").dataset.open = "";
    document.body.style.overflow = "";
    var tile = document.querySelector('.tile[data-index="' + index + '"]');
    index = -1;
    if (!fromHistory) CPM.hash.set({ file: null });
    if (tile) tile.focus();
  }

  function fromHash() {
    var name = CPM.hash.get("file");
    if (!name) { if (index >= 0) close(true); return; }
    for (var i = 0; i < media.length; i++) {
      if (media[i].name === name) { if (i !== index) show(i, true); return; }
    }
  }

  function bindLightbox() {
    $("lb-prev").addEventListener("click", function () { show(index - 1); });
    $("lb-next").addEventListener("click", function () { show(index + 1); });
    $("lb-close").addEventListener("click", function () { close(); });
    $("lb-download-btn").addEventListener("click", function () { $("lb-download").click(); });
    $("lb-slideshow").addEventListener("click", function () { slideshow === null ? startSlideshow() : stopSlideshow(); });
    $("lb-info-btn").addEventListener("click", function () {
      showInfo = !showInfo;
      CPM.store("gallery.info", showInfo);
      $("lb-info").classList.toggle("cpm-hidden", !showInfo);
      $("lb-info-btn").setAttribute("aria-pressed", String(showInfo));
      if (showInfo && index >= 0) renderInfo(media[index], $("lb-stage").firstChild);
    });
    document.addEventListener("keydown", function (e) {
      if ($("lightbox").classList.contains("cpm-hidden") || e.target.tagName === "INPUT" || e.target.tagName === "SELECT") return;
      if (e.key === "ArrowLeft") show(index - 1);
      else if (e.key === "ArrowRight") show(index + 1);
      else if (e.key === "Escape") close();
      else if (e.key === "i") $("lb-info-btn").click();
      else if (e.key === " " && !isVideo(media[index])) { e.preventDefault(); $("lb-slideshow").click(); }
      else return;
    });
    var startX = null, startY = 0;
    var stage = $("lb-stage");
    stage.addEventListener("touchstart", function (e) {
      if (e.touches.length !== 1) { startX = null; return; }
      startX = e.touches[0].clientX;
      startY = e.touches[0].clientY;
    }, { passive: true });
    stage.addEventListener("touchend", function (e) {
      if (startX === null) return;
      var dx = e.changedTouches[0].clientX - startX, dy = e.changedTouches[0].clientY - startY;
      startX = null;
      if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(dy) * 1.5) show(index + (dx < 0 ? 1 : -1));
      else if (dy > 90 && Math.abs(dy) > Math.abs(dx) * 1.5) close();
    });
    window.addEventListener("popstate", fromHash);
  }

  CPM.ready(function () {
    var dir = CPM.dirPath();
    var app = $("app");
    var intervalSel = el("select", { "aria-label": t("gallery.interval"), title: t("gallery.interval"), onchange: function () {
      interval = Number(intervalSel.value);
      CPM.store("gallery.interval", interval);
      if (slideshow !== null) scheduleSlide();
    } }, [2, 3, 5, 8, 10, 15, 30].map(function (s) { return el("option", { value: String(s), selected: s === interval, text: t("gallery.seconds", s) }); }));
    var slideBtn = el("button", { type: "button", text: "\u25B6 " + t("gallery.slideshow"), onclick: startSlideshow });
    CPM.header(dir, [slideBtn, intervalSel]);
    $("lb-close").textContent = "\u2715 " + t("common.close");
    $("lb-close").title = "Esc";
    $("lb-info-btn").textContent = "\u24D8 " + t("gallery.info");
    $("lb-info-btn").setAttribute("aria-pressed", String(showInfo));
    $("lb-download-btn").textContent = "\u2B07 " + t("common.download");
    $("lb-prev").title = t("common.previous");
    $("lb-next").title = t("common.next");
    updateSlideshowButton();
    bindLightbox();

    CPM.message(app, t("common.loading"));
    CPM.list(dir).then(function (items) {
      media = items.filter(function (it) { return isImage(it) || isVideo(it); });
      var dirs = items.filter(function (it) { return it.isDir; });
      var others = items.filter(function (it) { return !it.isDir && !isImage(it) && !isVideo(it); });
      slideBtn.disabled = !media.length;
      app.textContent = "";
      if (!items.length) return CPM.message(app, t("common.empty"));
      if (dirs.length) app.appendChild(el("ul", { class: "cpm-list" }, dirs.map(function (d) { return CPM.fileRow(d, "dir"); })));
      if (media.length) {
        app.appendChild(el("div", { class: "grid" }, media.map(function (m, i) {
          var thumb = isVideo(m)
            ? el("video", { src: m.path + "#t=0.5", preload: "metadata", muted: true, playsInline: true })
            : el("img", { src: m.path, alt: m.name, loading: "lazy", decoding: "async" });
          return el("button", { type: "button", class: "tile", title: m.name, dataset: { index: String(i) }, onclick: function () { show(i); } }, [
            thumb,
            isVideo(m) ? el("span", { class: "play", text: "\u25B6" }) : null,
            el("span", { class: "label", text: m.name })
          ]);
        })));
      }
      if (others.length) {
        app.appendChild(el("h2", { class: "cpm-section-title", text: t("common.other_files") }));
        app.appendChild(el("ul", { class: "cpm-list" }, others.map(function (f) { return CPM.fileRow(f, "file"); })));
      }
      fromHash();
    }).catch(function (e) {
      CPM.message(app, t("common.load_error", e.message), "error");
    });
  });
})();
