/*
 * Loaded synchronously in <head> of every page (before paint): theme, accent, glass and Home OS embedding.
 *
 * Device preferences: localStorage "cbm_ui" = { theme: 'dark'|'light'|'auto', accent, lang, text: s|m|l|xl,
 *   radius: round|soft|crisp, blur: 0-64, opacity: 4-30, icon: emerald|sky|violet|sunset|graphite, splash: bool }.
 * Inside Home OS (iframe through Home OS' same-origin proxy /proxy/<id>/, or ?embed=homeos&theme&accent&lang)
 * the page follows Home OS (theme, accent, glass, language when the device has not chosen one) WITHOUT
 * overwriting the device settings. Main page adds html.in-homeos so Home OS hides its own back button and we
 * draw a round "back" button that posts {type:'homeos:close'} (same contract as AppManager / OmniDrive).
 */
(function () {
  var h = document.documentElement;
  var ACCENTS = { '#38bdf8': 'sky', '#0ea5e9': 'sky', '#8b5cf6': 'violet', '#ec4899': 'pink', '#10b981': 'emerald', '#f59e0b': 'amber' };
  function ui() { try { return JSON.parse(localStorage.getItem('cbm_ui') || '{}') || {}; } catch (e) { return {}; } }
  var inFrame = window.parent !== window;
  var parentRoot = null;
  if (inFrame) { try { parentRoot = window.parent.document.documentElement; } catch (e) { parentRoot = null; } }

  // ---- Home OS embedding ----
  var emb = null;
  try {
    var q = new URLSearchParams(location.search);
    if (inFrame && q.get('embed') === 'homeos') {
      sessionStorage.setItem('cbm_embed', JSON.stringify({ theme: q.get('theme') || '', accent: (q.get('accent') || '').toLowerCase(), lang: (q.get('lang') || '').slice(0, 8) }));
    }
    if (inFrame) emb = JSON.parse(sessionStorage.getItem('cbm_embed') || 'null');
    if (inFrame && !emb && (window.__homeosShim || (parentRoot && parentRoot.style.getPropertyValue('--glass-blur')))) emb = {};
  } catch (e) {}
  if (emb && parentRoot) {
    try {
      var ps = parentRoot.style;
      emb.theme = emb.theme || ps.colorScheme || '';
      emb.accent = emb.accent || (ps.getPropertyValue('--accent') || '').trim().toLowerCase();
      emb.lang = emb.lang || parentRoot.lang || '';
    } catch (e) {}
  }
  window.CBM_EMBED = emb ? { theme: emb.theme === 'light' || emb.theme === 'dark' ? emb.theme : '', accent: ACCENTS[emb.accent] || '', lang: emb.lang || '' } : null;
  if (emb) h.dataset.embed = 'homeos';

  // ---- theme / accent ----
  window.CBM_APPLY_UI = function () {
    var u = ui(), e = window.CBM_EMBED;
    var theme = (e && e.theme) || u.theme || 'dark';
    if (theme === 'auto') theme = window.matchMedia && matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
    h.classList.toggle('light', theme === 'light');
    h.classList.toggle('dark', theme !== 'light');
    h.style.colorScheme = theme;
    var accent = (e && e.accent) || u.accent || 'sky';
    if (accent === 'sky') delete h.dataset.accent; else h.dataset.accent = accent;
    if (u.text && u.text !== 'm') h.dataset.text = u.text; else delete h.dataset.text;
    if (u.radius && u.radius !== 'soft') h.dataset.radius = u.radius; else delete h.dataset.radius;
    window.CBM_GLASS(u.blur, u.opacity);
    window.CBM_APPLY_ICON(u.icon);
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', theme === 'light' ? '#e5eef9' : '#090f1d');
  };

  // ---- glass material (same formula as Home OS / AppManager) ----
  window.CBM_GLASS = function (blur, opacity) {
    var b = blur == null ? 40 : +blur, o = (opacity == null ? 10 : +opacity) / 100, src = '';
    if (parentRoot && emb) {
      try {
        var hb = parseFloat(parentRoot.style.getPropertyValue('--glass-blur')), ho = parseFloat(parentRoot.style.getPropertyValue('--glass-opacity'));
        if (!isNaN(hb) && !isNaN(ho)) { b = hb; o = ho; src = 'homeos'; }
      } catch (e) {}
    }
    b = Math.max(0, Math.min(64, b)); o = Math.max(0.04, Math.min(0.3, o));
    var st = h.style, ad = Math.max(0.035, o - 0.02);
    var mix = function (a) {
      var B = 0.5, A = a + B * (1 - a), c = function (v) { return Math.round((255 * a + v * B * (1 - a)) / A); };
      return 'rgba(' + c(16) + ', ' + c(23) + ', ' + c(42) + ', ' + A.toFixed(3) + ')';
    };
    st.setProperty('--glass-blur-px', b + 'px');
    st.setProperty('--glass-a', String(ad));
    st.setProperty('--glass-a-light', String(Math.min(0.55, 0.2 + o)));
    st.setProperty('--glass-tint', mix(ad));
    st.setProperty('--glass-tint-hover', mix(ad + 0.05));
    if (src) h.dataset.glassSrc = src; else delete h.dataset.glassSrc;
  };

  // ---- app icon variant (tab icon, Add to Home Screen, brand images) ----
  var ICONS = ['sky', 'violet', 'sunset', 'graphite'];
  window.CBM_ICON_URL = function (id) { return ICONS.indexOf(id) >= 0 ? 'static/icons/icon-' + id + '.png' : 'static/icon.png'; };
  window.CBM_APPLY_ICON = function (id) {
    var url = window.CBM_ICON_URL(id);
    var links = document.querySelectorAll('link[rel="icon"], link[rel="apple-touch-icon"]');
    for (var i = 0; i < links.length; i++) links[i].setAttribute('href', url);
    var imgs = document.querySelectorAll('img[data-brand-icon]');
    for (var j = 0; j < imgs.length; j++) imgs[j].setAttribute('src', url);
  };
  document.addEventListener('DOMContentLoaded', function () { window.CBM_APPLY_ICON(ui().icon); });

  // ---- splash (main page, when opened as an app: Home Screen PWA or inside Home OS) ----
  var standalone = window.navigator.standalone === true || (window.matchMedia && matchMedia('(display-mode: standalone)').matches);
  if (h.dataset.page === 'app' && (standalone || emb) && ui().splash !== false && !sessionStorage.getItem('cbm_splashed')) {
    try { sessionStorage.setItem('cbm_splashed', '1'); } catch (e) {}
    var css = document.createElement('style');
    css.textContent = '#cbm-splash{position:fixed;inset:0;z-index:9999;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:14px;' +
      'background:var(--bg-base,#090f1d);transition:opacity .35s ease}#cbm-splash.out{opacity:0;pointer-events:none}' +
      '#cbm-splash img{width:96px;height:96px;border-radius:22.5%;box-shadow:0 18px 40px -16px rgba(0,0,0,.6);animation:cbm-pop .5s cubic-bezier(.2,.9,.3,1.2)}' +
      '#cbm-splash b{font:800 17px/1 system-ui,-apple-system,sans-serif;letter-spacing:-.01em;color:var(--text-primary,#fff);opacity:.9}' +
      '@keyframes cbm-pop{from{transform:scale(.82);opacity:0}to{transform:none;opacity:1}}@media (prefers-reduced-motion:reduce){#cbm-splash img{animation:none}}';
    document.head.appendChild(css);
    document.addEventListener('DOMContentLoaded', function () {
      var el = document.createElement('div');
      el.id = 'cbm-splash';
      el.innerHTML = '<img alt="" src="' + window.CBM_ICON_URL(ui().icon) + '"><b>Backup Manager</b>';
      document.body.appendChild(el);
      var t0 = Date.now();
      var hide = function () { setTimeout(function () { el.classList.add('out'); setTimeout(function () { el.remove(); }, 400); }, Math.max(0, 650 - (Date.now() - t0))); };
      if (document.readyState === 'complete') hide(); else window.addEventListener('load', hide);
    });
  }

  window.CBM_APPLY_UI();
  if (emb && parentRoot) {
    try {
      new window.parent.MutationObserver(function () {
        try {
          var ps = parentRoot.style;
          window.CBM_EMBED.theme = ps.colorScheme === 'light' || ps.colorScheme === 'dark' ? ps.colorScheme : window.CBM_EMBED.theme;
          window.CBM_EMBED.accent = ACCENTS[(ps.getPropertyValue('--accent') || '').trim().toLowerCase()] || window.CBM_EMBED.accent;
        } catch (e) {}
        window.CBM_APPLY_UI();
      }).observe(parentRoot, { attributes: true, attributeFilter: ['style', 'lang'] });
    } catch (e) {}
  }
  if (window.matchMedia) {
    try { matchMedia('(prefers-color-scheme: light)').addEventListener('change', function () { if (ui().theme === 'auto') window.CBM_APPLY_UI(); }); } catch (e) {}
  }
})();
