/*
 * Shared Alpine mixin for every page: language, toast, formatting, Home OS embedding.
 * Pages build their component with Object.assign(CBM_BASE(), {...}).
 */
window.CBM_BASE = function () {
  return {
    lang: CBM_I18N.lang(),
    embedded: !!window.CBM_EMBED,
    toast: { msg: '', type: 'success', timer: null },

    t(key) { return CBM_I18N.t(this.lang, key); },
    tr(txt) { return CBM_I18N.server(this.lang, txt); },

    showToast(msg, type = 'success') {
      clearTimeout(this.toast.timer);
      this.toast.msg = this.tr(msg);
      this.toast.type = type;
      this.toast.timer = setTimeout(() => { this.toast.msg = ''; }, type === 'error' ? 7000 : 4500);
    },

    formatSize(mb) {
      const v = Number(mb || 0);
      if (v >= 1024) return (v / 1024).toFixed(2).replace(/\.?0+$/, '') + ' GB';
      return v.toFixed(2).replace(/\.?0+$/, '') + ' MB';
    },
    shortTime(ts) { return ts && ts.length >= 16 ? ts.substring(0, 16) : (ts || ''); },
    // "YYYY-MM-DD HH:MM:SS" (server local time) -> "5 min ago" / "Yesterday 00:30" / "13/12 00:30"
    relTime(ts) {
      const m = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2})/.exec(ts || '');
      if (!m) return ts || '';
      const d = new Date(+m[1], m[2] - 1, +m[3], +m[4], +m[5]);
      const now = new Date(), mins = Math.floor((now - d) / 60000), hm = m[4] + ':' + m[5];
      if (mins < 1) return this.t('justNow');
      if (mins < 60) return mins + ' ' + this.t('minAgo');
      const day = x => new Date(x.getFullYear(), x.getMonth(), x.getDate());
      const days = Math.round((day(now) - day(d)) / 86400000);
      if (days === 0) return Math.floor(mins / 60) + ' ' + this.t('hourAgo');
      if (days === 1) return this.t('yesterday') + ' ' + hm;
      if (days < 7) return days + ' ' + this.t('daysAgo');
      return m[3] + '/' + m[2] + (+m[1] === now.getFullYear() ? '' : '/' + m[1]) + ' ' + hm;
    },

    uiPrefs() { try { return JSON.parse(localStorage.getItem('cbm_ui') || '{}') || {}; } catch (e) { return {}; } },
    saveUiPrefs(p) { localStorage.setItem('cbm_ui', JSON.stringify(p)); window.CBM_APPLY_UI(); },

    // Home OS contract (same as AppManager / OmniDrive): html.in-homeos + postMessage homeos:ready / homeos:close
    embedInit() {
      if (!this.embedded) return;
      document.documentElement.classList.add('in-homeos');
      if (window.CBM_IN_SHEET) return;   // Settings sheet: the main page already talks to Home OS
      this.embedPost('homeos:ready');
    },
    embedPost(type) { try { window.parent.postMessage({ type, source: 'backup-manager' }, '*'); } catch (e) {} },
    leaveEmbed() { this.embedPost('homeos:close'); },

    async copyText(text) {
      if (navigator.clipboard && window.isSecureContext) { await navigator.clipboard.writeText(text); return; }
      const ta = document.createElement('textarea');
      ta.value = text; ta.style.position = 'fixed'; ta.style.left = '-9999px';
      document.body.appendChild(ta); ta.focus(); ta.select();
      try { if (!document.execCommand('copy')) throw new Error('copy'); } finally { document.body.removeChild(ta); }
    }
  };
};
