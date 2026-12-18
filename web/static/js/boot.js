/*
 * Loaded synchronously in <head> of every page (before paint): theme, accent, glass and Home OS embedding.
 *
 * Device preferences: localStorage "cbm_ui" = { theme: 'dark'|'light'|'auto', accent, lang, text: s|m|l|xl,
 *   radius: round|soft|crisp, blur: 0-64, opacity: 4-30, icon: emerald|sky|violet|sunset|graphite, splash: bool,
 *   zoom: bool (home-screen app may pinch-zoom, window.HOS_ZOOM) }.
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

  // ---- Settings opened as a sheet over the main page (iframe, same origin) ----
  // The main page sets CBM_SHEET_HOST; the sheet then follows the main page's embedding (Home OS or
  // not) instead of guessing from the parent, and takes its safe-area insets (env() is 0 in an iframe).
  var inSheet = false;
  if (inFrame && parentRoot) { try { inSheet = window.parent.CBM_SHEET_HOST === true; } catch (e) { inSheet = false; } }
  window.CBM_IN_SHEET = inSheet;
  // Pages that replace the whole app (sign-in): from the sheet, navigate the main page instead.
  window.CBM_TOP_REPLACE = function (url) { try { if (inSheet) { window.parent.location.replace(url); return; } } catch (e) {} location.replace(url); };
  if (inSheet) {
    h.dataset.sheet = '1';
    try {
      var pd = window.parent.document, probe = pd.createElement('div');
      probe.style.cssText = 'position:fixed;visibility:hidden;pointer-events:none;padding-top:env(safe-area-inset-top);padding-bottom:env(safe-area-inset-bottom)';
      pd.body.appendChild(probe);
      var pcs = window.parent.getComputedStyle(probe);
      h.style.setProperty('--sat', pcs.paddingTop); h.style.setProperty('--sab', pcs.paddingBottom);
      pd.body.removeChild(probe);
    } catch (e) {}
  }

  // ---- Home OS embedding ----
  var emb = null;
  if (inSheet) {
    try { var pe = window.parent.CBM_EMBED; emb = pe ? { theme: '', accent: '', lang: pe.lang || '' } : null; } catch (e) { emb = null; }
  }
  if (!inSheet) try {
    var q = new URLSearchParams(location.search);
    if (inFrame && q.get('embed') === 'homeos') {
      sessionStorage.setItem('cbm_embed', JSON.stringify({ theme: q.get('theme') || '', accent: (q.get('accent') || '').toLowerCase(), lang: (q.get('lang') || '').slice(0, 8) }));
    }
    if (inFrame) emb = JSON.parse(sessionStorage.getItem('cbm_embed') || 'null');
    if (inFrame && !emb && (window.__homeosShim || (parentRoot && parentRoot.style.getPropertyValue('--glass-blur')))) emb = {};
  } catch (e) {}
  if (emb && parentRoot && !inSheet) {
    try {
      var ps = parentRoot.style;
      emb.theme = emb.theme || ps.colorScheme || '';
      emb.accent = emb.accent || (ps.getPropertyValue('--accent') || '').trim().toLowerCase();
      emb.lang = emb.lang || parentRoot.lang || '';
    } catch (e) {}
  }
  window.CBM_EMBED = emb ? { theme: emb.theme === 'light' || emb.theme === 'dark' ? emb.theme : '', accent: ACCENTS[emb.accent] || '', lang: emb.lang || '' } : null;
  if (inSheet && emb) { try { var pE = window.parent.CBM_EMBED; window.CBM_EMBED.theme = pE.theme; window.CBM_EMBED.accent = pE.accent; } catch (e) {} }
  if (emb) h.dataset.embed = 'homeos';

  // ---- zoom (home-screen app) ----
  /* Home-screen app: no pinch / double-tap / focus zoom unless Settings → Appearance → Allow zoom (cbm_ui.zoom). Same snippet as the rest of the Home OS family */(function(){var d=document.documentElement,vp=document.querySelector('meta[name="viewport"]');if(!vp)return;var orig=vp.content,base=orig.replace(/,\s*(maximum-scale|user-scalable)=[^,]*/g,''),pwa=false,on=null,st=function(e){e.preventDefault()},sp=function(e){if(e.scale!==undefined&&e.scale!==1)e.preventDefault()};try{pwa=!!(navigator.standalone||matchMedia('(display-mode: standalone)').matches)}catch(e){}window.HOS_ZOOM=function(allow){var b=pwa&&!allow;vp.setAttribute('content',b?base+', maximum-scale=1, user-scalable=no':(allow?base:orig));d.style.touchAction=b?'manipulation':'';if(b===on)return;on=b;var f=b?'addEventListener':'removeEventListener';document[f]('gesturestart',st,{passive:false});document[f]('gesturechange',st,{passive:false});document[f]('touchmove',sp,{passive:false})};var a=false;try{a=(JSON.parse(localStorage.getItem('cbm_ui')||'{}')||{}).zoom===true}catch(e){}window.HOS_ZOOM(a)})();

  // ---- theme / accent ----
  // `draft` (Settings → Appearance before Save) previews settings without storing them.
  window.CBM_APPLY_UI = function (draft) {
    var u = draft || ui(), e = window.CBM_EMBED;
    var theme = (e && e.theme) || u.theme || 'dark';
    if (theme === 'auto') theme = window.matchMedia && matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
    h.classList.toggle('light', theme === 'light');
    h.classList.toggle('dark', theme !== 'light');
    h.style.colorScheme = theme;
    var accent = (e && e.accent) || u.accent || 'sky';
    if (accent === 'sky') delete h.dataset.accent; else h.dataset.accent = accent;
    if (u.text && u.text !== 'm') h.dataset.text = u.text; else delete h.dataset.text;
    h.dataset.radius = u.radius === 'soft' || u.radius === 'crisp' ? u.radius : 'round';
    window.CBM_GLASS(u.blur, u.opacity);
    window.CBM_APPLY_ICON(u.icon);
    // Allow zoom: this page, and the main page under the Settings sheet (its viewport is the one that zooms)
    try { window.HOS_ZOOM(u.zoom === true); if (inSheet && window.parent.HOS_ZOOM) window.parent.HOS_ZOOM(u.zoom === true); } catch (e) {}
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
  // (event "cbm:ready"), at least 1.6 s, at most 10 s, with the icon zooming out and a circular reveal.
  var SPLASH_CSS = '#cbm-splash{position:fixed;inset:0;z-index:9999;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:22px;' +
    'background:radial-gradient(120% 80% at 50% 38%,color-mix(in srgb,var(--bg-base,#090f1d) 80%,#34d399),var(--bg-base,#090f1d));' +
    'clip-path:circle(150% at 50% 42%);transition:clip-path .6s cubic-bezier(.6,0,.2,1),opacity .6s ease}' +
    '#cbm-splash.out{clip-path:circle(0% at 50% 42%);opacity:.5;pointer-events:none}' +
    '#cbm-splash .stage{position:relative;width:170px;height:170px;display:flex;align-items:center;justify-content:center}' +
    '#cbm-splash .halo{position:absolute;inset:18px;border-radius:50%;background:radial-gradient(circle,rgba(52,211,153,.55),rgba(56,189,248,.25) 45%,transparent 70%);filter:blur(14px);animation:cbm-halo 2.2s ease-in-out infinite}' +
    '#cbm-splash svg.sp-ring{position:absolute;inset:0;width:100%;height:100%;animation:cbm-spin 1.6s linear infinite}' +
    '#cbm-splash svg.sp-ring circle{fill:none;stroke-width:4;stroke-linecap:round}' +
    '#cbm-splash svg.sp-ring .trk{stroke:rgba(148,163,184,.18)}' +
    '#cbm-splash svg.sp-ring .arc{stroke:url(#cbm-g);stroke-dasharray:120 400;animation:cbm-dash 1.6s ease-in-out infinite}' +
    '#cbm-splash .orb{position:absolute;inset:0;animation:cbm-spin 3.2s linear infinite reverse}' +
    '#cbm-splash .orb i{position:absolute;width:8px;height:8px;border-radius:50%;background:#34d399;box-shadow:0 0 12px #34d399}' +
    '#cbm-splash .orb i:nth-child(1){top:4px;left:81px}#cbm-splash .orb i:nth-child(2){bottom:22px;left:16px;background:#38bdf8;box-shadow:0 0 12px #38bdf8;width:6px;height:6px}' +
    '#cbm-splash .orb i:nth-child(3){bottom:22px;right:16px;background:#a78bfa;box-shadow:0 0 12px #a78bfa;width:5px;height:5px}' +
    '#cbm-splash img{position:relative;width:104px;height:104px;border-radius:23%;box-shadow:0 22px 48px -18px rgba(0,0,0,.6);' +
    'animation:cbm-pop .7s cubic-bezier(.2,.9,.3,1.3) both,cbm-breathe 2.2s .7s ease-in-out infinite}' +
    '#cbm-splash .t{font:800 23px/1 system-ui,-apple-system,sans-serif;letter-spacing:-.02em;display:flex;align-items:center;gap:8px;animation:cbm-up .6s .2s ease both}' +
    '#cbm-splash .t b{background:linear-gradient(90deg,var(--text-primary,#fff) 0%,var(--text-primary,#fff) 40%,#6ee7b7 50%,var(--text-primary,#fff) 60%,var(--text-primary,#fff) 100%);' +
    'background-size:250% 100%;-webkit-background-clip:text;background-clip:text;color:transparent;animation:cbm-shine 2.4s .8s linear infinite}' +
    '#cbm-splash .t i{font:800 11px/1 system-ui,sans-serif;font-style:normal;padding:4px 7px;border-radius:7px;color:#93c5fd;border:1px solid rgba(147,197,253,.45);background:rgba(59,130,246,.15)}' +
    '#cbm-splash .s{font:600 13px/1 system-ui,-apple-system,sans-serif;color:var(--text-secondary,#94a3b8);display:flex;gap:4px;align-items:center;animation:cbm-up .6s .35s ease both}' +
    '#cbm-splash .s span{width:5px;height:5px;border-radius:50%;background:currentColor;animation:cbm-dot 1.2s ease-in-out infinite}' +
    '#cbm-splash .s span:nth-child(2){animation-delay:.15s}#cbm-splash .s span:nth-child(3){animation-delay:.3s}' +
    '#cbm-splash.out .stage{transform:scale(1.6);opacity:0;transition:transform .5s ease,opacity .4s ease}' +
    '#cbm-splash.out .t,#cbm-splash.out .s{opacity:0;transition:opacity .2s}' +
    '@keyframes cbm-pop{from{transform:scale(.4) rotate(-14deg);opacity:0}to{transform:none;opacity:1}}' +
    '@keyframes cbm-breathe{0%,100%{transform:scale(1)}50%{transform:scale(1.06)}}' +
    '@keyframes cbm-halo{0%,100%{transform:scale(.85);opacity:.6}50%{transform:scale(1.1);opacity:1}}' +
    '@keyframes cbm-spin{to{transform:rotate(360deg)}}' +
    '@keyframes cbm-dash{0%{stroke-dasharray:20 480;stroke-dashoffset:0}50%{stroke-dasharray:200 300;stroke-dashoffset:-60}100%{stroke-dasharray:20 480;stroke-dashoffset:-480}}' +
    '@keyframes cbm-shine{from{background-position:100% 0}to{background-position:-150% 0}}' +
    '@keyframes cbm-up{from{transform:translateY(12px);opacity:0}to{transform:none;opacity:1}}' +
    '@keyframes cbm-dot{0%,100%{opacity:.25;transform:translateY(0)}50%{opacity:1;transform:translateY(-3px)}}' +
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
      el.innerHTML = '<div class="stage"><div class="halo"></div>' +
        '<svg class="sp-ring" viewBox="0 0 170 170"><defs><linearGradient id="cbm-g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#34d399"/><stop offset="1" stop-color="#38bdf8"/></linearGradient></defs>' +
        '<circle class="trk" cx="85" cy="85" r="78"/><circle class="arc" cx="85" cy="85" r="78"/></svg>' +
        '<div class="orb"><i></i><i></i><i></i></div><img alt="" src="' + window.CBM_ICON_URL(ui().icon) + '"></div>' +
        '<div class="t"><b>Backup Manager</b> <i>Pro</i></div><div class="s"><span></span><span></span><span></span></div>';
      document.body.appendChild(el);
      h.classList.remove('cbm-pre');
      var t0 = Date.now(), done = false;
      var hide = function () {
        if (done) return; done = true;
        setTimeout(function () { el.classList.add('out'); setTimeout(function () { el.remove(); }, 600); }, Math.max(0, (preview ? 2600 : 1600) - (Date.now() - t0)));
      };
      if (preview) { hide(); return; }
      window.addEventListener('cbm:ready', hide, { once: true });
      setTimeout(hide, 10000);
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

  // The dashboard has its first data (cbm:ready): keep the timings of this load for Settings → About
  // ("Last app start"), so a slow start can be told apart: network, server or this device.
  if (h.dataset.page === 'app' && !inSheet) {
    window.addEventListener('cbm:ready', function () {
      try {
        var ready = performance.now(), n = performance.getEntriesByType('navigation')[0];
        if (!n || n.type === 'back_forward') return;
        var api = performance.getEntriesByType('resource').filter(function (r) { return /\/api\/overview/.test(r.name); })[0];
        var standalone = (window.matchMedia && matchMedia('(display-mode: standalone)').matches) || navigator.standalone;
        localStorage.setItem('cbm_lt', JSON.stringify({ at: Date.now(), conn: Math.round(n.requestStart || 0),
          wait: Math.round(n.requestStart ? n.responseStart - n.requestStart : n.responseStart), html: Math.round(n.responseEnd),
          api: api ? Math.round(api.responseEnd - api.startTime) : 0, reuse: n.connectStart === n.connectEnd,
          ready: Math.round(ready), splash: !!document.getElementById('cbm-splash'),
          how: inFrame ? 'homeos' : standalone ? 'pwa' : 'browser' }));
      } catch (e) {}
    }, { once: true });
  }

  window.CBM_APPLY_UI();
  if (emb && parentRoot && !inSheet) {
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
