// Settings → Recovery key. Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  rk: { pass: '', key: '', importPass: '', out: '', busy: false },

  // ---------- recovery key ----------
  async exportKey() {
    this.rk.busy = true; this.rk.out = '';
    try {
      const r = await CBM_API('api/recovery-key/export', { method: 'POST', body: { passphrase: this.rk.pass } });
      this.rk.pass = '';
      try { await this.copyText(r.recovery_key); this.showToast(this.t('keyCopied')); } catch (e) { this.rk.out = r.recovery_key; this.showToast(this.t('keyShown'), 'error'); }
    } catch (e) { this.showToast(e.message, 'error'); } finally { this.rk.busy = false; }
  },
  async importKey() {
    this.rk.busy = true;
    try {
      await CBM_API('api/recovery-key/import', { method: 'POST', body: { recovery_key: this.rk.key, passphrase: this.rk.importPass } });
      this.rk.key = ''; this.rk.importPass = '';
      this.showToast(this.t('keyRestored'));
      await this.load();
    } catch (e) { this.showToast(e.message, 'error'); } finally { this.rk.busy = false; }
  }
}));
