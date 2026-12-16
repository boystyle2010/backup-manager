// Settings → Cloud (connection test, quota, rclone.conf). Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  rclone: { open: false, text: '', path: '' },
  ct: { 1: null, 2: null, busy: 0 },

  // ---------- cloud test / quota ----------
  async testCloud(which) {
    if (this.changes()) { this.showToast(this.t('saveFirst'), 'error'); return; }
    this.ct.busy = which; this.ct[which] = null;
    try { this.ct[which] = await CBM_API('api/cloud/test', { method: 'POST', body: { which } }); }
    catch (e) { this.ct[which] = { ok: false, error: this.errText(e) }; } finally { this.ct.busy = 0; }
  },
  quotaPct(a) { return a && a.total ? Math.min(100, Math.round((a.used || 0) / a.total * 100)) : 0; },

  // ---------- rclone ----------
  async toggleRcloneEditor() {
    this.rclone.open = !this.rclone.open;
    if (this.rclone.open) {
      try { const r = await CBM_API('api/rclone/config'); this.rclone.text = r.config_text; this.rclone.path = r.path; } catch (e) { this.showToast(e.message, 'error'); }
    } else { this.rclone.text = ''; }
  },
  async saveRclone() {
    try {
      const r = await CBM_API('api/rclone/config', { method: 'POST', body: { config_text: this.rclone.text } });
      this.data.rclone = { configured: r.remotes.length > 0, remotes: r.remotes };
      this.rclone.open = false; this.rclone.text = '';
      this.showToast(this.t('rcloneSaved'));
    } catch (e) { this.showToast(e.message, 'error'); }
  }
}));
