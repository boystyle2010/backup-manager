// Settings → Verify. Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  vr: { report: null, busy: false },

  // ---------- verify ----------
  async loadVerify() {
    try { this.vr.report = await CBM_API('api/verify/report'); } catch (e) {}
  },
  async runVerify() {
    this.vr.busy = true;
    try {
      await CBM_API('api/verify/run', { method: 'POST' });
      for (let i = 0; i < 1200; i++) {
        await new Promise(r => setTimeout(r, 1500));
        const st = await CBM_API('api/task-status');
        if (!st.active) break;
      }
      await this.loadVerify();
      const ov = await CBM_API('api/overview'); this.data.verify = ov.verify;
      this.showToast(this.vr.report && this.vr.report.problems ? this.vr.report.problems + ' ' + this.t('vProblems') : this.t('vAllOk'), this.vr.report && this.vr.report.problems ? 'error' : 'success');
    } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.vr.busy = false; }
  },
  vIssue(txt) { return CBM_I18N.verifyIssue(this.lang, txt); }
}));
