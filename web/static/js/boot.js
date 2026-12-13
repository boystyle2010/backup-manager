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

  // ---- splash screen ----
  // Main page, once per app start (not on reload / back in the same tab session), in the browser and as a
  // Home Screen app. Not inside Home OS (it has its own splash), like AppManager Pro. Settings → Appearance
  // turns it off and "Preview" plays it (CBM_SPLASH(true)). Closes when the first data has loaded
  // (event "cbm:ready"), at least 1.2 s, at most 6 s, with the icon zooming out and a circular reveal.
  var SPLASH_CSS = '#cbm-splash{position:fixed;inset:0;z-index:9999;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:16px;' +
    'background:radial-gradient(120% 80% at 50% 35%,color-mix(in srgb,var(--bg-base,#090f1d) 82%,#34d399),var(--bg-base,#090f1d));' +
    'clip-path:circle(150% at 50% 45%);transition:clip-path .55s cubic-bezier(.6,0,.2,1),opacity .55s ease}' +
    '#cbm-splash.out{clip-path:circle(0% at 50% 45%);opacity:.6;pointer-events:none}' +
    '#cbm-splash img{width:104px;height:104px;border-radius:23%;box-shadow:0 22px 48px -18px rgba(0,0,0,.6);animation:cbm-pop .6s cubic-bezier(.2,.9,.3,1.25) both}' +
    '#cbm-splash.out img{transform:scale(1.5);opacity:0;transition:transform .45s ease,opacity .35s ease}' +
    '#cbm-splash .t{font:800 22px/1 system-ui,-apple-system,sans-serif;letter-spacing:-.02em;color:var(--text-primary,#fff);display:flex;align-items:center;gap:8px;animation:cbm-up .6s .15s ease both}' +
    '#cbm-splash .t i{font:800 11px/1 system-ui,sans-serif;font-style:normal;padding:4px 7px;border-radius:7px;color:#93c5fd;border:1px solid rgba(147,197,253,.45);background:rgba(59,130,246,.15)}' +
    '#cbm-splash .bar{width:120px;height:4px;border-radius:4px;background:rgba(148,163,184,.25);overflow:hidden;animation:cbm-up .6s .25s ease both}' +
    '#cbm-splash .bar:after{content:"";display:block;height:100%;width:40%;border-radius:4px;background:linear-gradient(90deg,#34d399,#38bdf8);animation:cbm-bar 1s ease-in-out infinite}' +
    '@keyframes cbm-pop{from{transform:scale(.6) rotate(-8deg);opacity:0}to{transform:none;opacity:1}}' +
    '@keyframes cbm-up{from{transform:translateY(10px);opacity:0}to{transform:none;opacity:1}}' +
    '@keyframes cbm-bar{from{transform:translateX(-100%)}to{transform:translateX(250%)}}' +
    'html.cbm-pre body>*:not(#cbm-splash){visibility:hidden}' +
    '@media (prefers-reduced-motion:reduce){#cbm-splash,#cbm-splash *{animation:none!important;transition:opacity .2s!important}#cbm-splash.out{clip-path:none;opacity:0}}';
  window.CBM_SPLASH = function (preview) {
    if (document.getElementById('cbm-splash')) return;
    if (!document.getElementById('cbm-splash-css')) {
      var css = document.createElement('style'); css.id = 'cbm-splash-css'; css.textContent = SPLASH_CSS; document.head.appendChild(css);
    }
    var show = function () {
      var el = document.createElement('div');
      el.id = 'cbm-splash';
      el.setAttribute('aria-hidden', 'true');
      el.innerHTML = '<img alt="" src="' + window.CBM_ICON_URL(ui().icon) + '"><div class="t">Backup Manager <i>Pro</i></div><div class="bar"></div>';
      document.body.appendChild(el);
      h.classList.remove('cbm-pre');
      var t0 = Date.now(), done = false;
      var hide = function () {
        if (done) return; done = true;
        setTimeout(function () { el.classList.add('out'); setTimeout(function () { el.remove(); }, 600); }, Math.max(0, (preview ? 1800 : 1200) - (Date.now() - t0)));
      };
      if (preview) { hide(); return; }
      window.addEventListener('cbm:ready', hide, { once: true });
      setTimeout(hide, 6000);
      if (preview === false) el.addEventListener('click', hide);
    };
    if (document.body) show(); else document.addEventListener('DOMContentLoaded', show);
  };
  var navType = '';
  try { var nav = performance.getEntriesByType('navigation')[0]; navType = nav ? nav.type : ''; } catch (e) {}
  if (h.dataset.page === 'app' && !emb && ui().splash !== false && !sessionStorage.getItem('cbm_splashed') && navType !== 'back_forward') {
    try { sessionStorage.setItem('cbm_splashed', '1'); } catch (e) {}
    h.classList.add('cbm-pre');
    window.CBM_SPLASH(false);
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
