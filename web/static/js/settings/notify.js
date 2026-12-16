// Settings → Notifications. Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  nt: { busy: false, results: null },

  // ---------- notifications ----------
  async testNotify() {
    if (this.changes()) { this.showToast(this.t('saveFirst'), 'error'); return; }
    this.nt.busy = true; this.nt.results = null;
    try {
      const r = await CBM_API('api/notify/test', { method: 'POST' });
      this.nt.results = r.results;
      const bad = Object.values(r.results).filter(v => v !== 'ok').length;
      this.showToast(bad ? this.t('ntSomeFailed') : this.t('ntSent'), bad ? 'error' : 'success');
    } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.nt.busy = false; }
  },
  errText(e) { return e.code && this.t('err_' + e.code) !== 'err_' + e.code ? this.t('err_' + e.code) : e.message; }
}));
