// Settings → About (updates). Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  upd: { busy: false, data: null, error: '' },

  // ---------- updates (GitHub releases, checked by the server) ----------
  async checkUpdate(force) {
    this.upd.busy = true; this.upd.error = '';
    try {
      this.upd.data = await CBM_API('api/update/check' + (force ? '?force=1' : ''));
      if (force) this.showToast(this.upd.data.has_update ? this.t('updAvailable') + ' v' + this.upd.data.latest : this.t('updLatest'));
    } catch (e) { this.upd.error = this.t('updFailed'); }
    finally { this.upd.busy = false; }
  },
  // Release notes are Markdown: turn them into plain blocks (heading / bullet / text) rendered with x-text (no HTML injection)
  updNotes() {
    const raw = (this.upd.data && this.upd.data.notes) || '';
    const clean = t => t.replace(/\*\*(.+?)\*\*/g, '$1').replace(/`([^`]*)`/g, '$1').replace(/(^|\s)[_*]([^_*]+)[_*](?=\s|$|[.,:;])/g, '$1$2')
      .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1').replace(/<[^>]*>/g, '').trim();
    const out = [];
    for (const line of raw.split(/\r?\n/)) {
      let m;
      if (!line.trim() || /^\s*(---+|\*\*\*+)\s*$/.test(line)) continue;
      if ((m = /^\s*#{1,6}\s+(.*)$/.exec(line))) out.push({ k: 'h', t: clean(m[1]) });
      else if ((m = /^\s*[-*+]\s+(.*)$/.exec(line))) out.push({ k: 'li', t: clean(m[1]) });
      else out.push({ k: 'p', t: clean(line) });
      if (out.length >= 60) break;
    }
    return out.filter(b => b.t);
  },
  updCheckedAgo() {
    const at = this.upd.data && this.upd.data.checked_at;
    if (!at) return '';
    const d = new Date(at * 1000), p = n => String(n).padStart(2, '0');
    return this.relTime(`${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`).toLowerCase();
  }
}));
