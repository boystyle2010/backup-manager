// Settings → History. Mixed into settingsPage() (settings.js).
const HIST_KINDS = { backup: ['i-archive', 'from-sky-400 to-blue-600'], restore: ['i-restore', 'from-violet-400 to-fuchsia-500'],
  verify: ['i-check-circle', 'from-emerald-400 to-emerald-600'], cloud_sync: ['i-cloud-up', 'from-indigo-400 to-indigo-600'],
  cloud_pull: ['i-cloud-down', 'from-cyan-400 to-cyan-600'], security: ['i-shield', 'from-rose-400 to-rose-600'] };

CBM_SETTINGS_PART(() => ({
  hist: { items: [], kind: '', busy: false, open: '' },

  // ---------- history ----------
  async loadHistory() {
    this.hist.busy = true;
    try { this.hist.items = (await CBM_API('api/history?limit=150' + (this.hist.kind ? '&kind=' + this.hist.kind : ''))).items; }
    catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.hist.busy = false; }
  },
  setHistKind(k) { this.hist.kind = k; this.loadHistory(); },
  histIcon(kind) { return HIST_KINDS[kind] || ['i-info', 'from-slate-400 to-slate-600']; },
  histTitle(e) { return e.kind === 'security' ? this.t('sec_' + String(e.title || '').split(' ')[0]) : this.t('hk_' + e.kind); },
  histSub(e) {
    if (e.kind !== 'security') return this.histApps(e) || this.tr(e.detail);
    const ip = String(e.title || '').split(' ')[1] || '';
    return ip + (e.detail ? ' · ' + this.t('why_' + e.detail) : '');
  },
  async unblockIp(b, trust) {
    if (!confirm(this.t(trust ? 'trustConfirm' : 'unblockConfirm') + '\n' + b.ip)) return;
    try {
      await CBM_API('api/auth/blocked-ips/' + encodeURIComponent(b.ip) + (trust ? '?trust=true' : ''), { method: 'DELETE' });
      await this.loadSecurity(); this.showToast(this.t('ipUnblocked'));
    } catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  epochTime(s) { return s ? new Date(s * 1000).toLocaleTimeString(this.lang === 'vi' ? 'vi-VN' : 'en-US', { hour: '2-digit', minute: '2-digit' }) : ''; },
  histApps(e) {
    const names = [...new Set((e.items || []).map(x => x.app).filter(x => x && x !== '*'))];
    return names.length > 3 ? names.slice(0, 3).join(', ') + ' +' + (names.length - 3) : names.join(', ');
  },
  async clearHistory() {
    if (!confirm(this.t('histClearConfirm'))) return;
    try { await CBM_API('api/history', { method: 'DELETE' }); this.hist.items = []; } catch (e) { this.showToast(this.errText(e), 'error'); }
  }
}));
