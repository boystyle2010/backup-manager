/* Main page: containers, snapshots, backup / restore / delete / cloud push-pull, task progress. */
// Settings opens as a sheet over this page (like AppManager / Home OS): an iframe of /settings that
// slides in from the right and out again, loaded once in the background so opening is instant.
window.CBM_SHEET_HOST = true;

window.backupManager = function () {
  return Object.assign(CBM_BASE(), {
    loaded: false,
    refreshing: false,
    cloudSyncing: false,
    tab: sessionStorage.getItem('cbm_tab') || 'apps',
    search: '',
    filterApp: 'ALL',
    details: {},
    versionsOpen: {},
    selectMode: false,
    selected: [],
    reportOpen: false,
    taskMin: false,
    pollTimer: null,
    task: { active: false, title: '', detail: '', progress: 0, status: 'idle' },
    cloud: { open: false, mode: 'push', target: 'ALL', apps: [], loading: false },
    rs: { open: false, snap: null, versions: [], versionId: '', source: 'ssd', recreate: false, allowUnverified: false, missing: '', allowMissing: false },
    del: { open: false, group: null, versionId: '', busy: false },
    ap: { open: false, name: '', busy: false, f: {} },
    data: {
      version: '', auth: { mode: 'stored' },
      disk: { free_gb: 0, used_gb: 0, total_gb: 0, percent: 0, appdata_size_mb: 0, backup_size_mb: 0 },
      containers: [], app_names: [], ssd_apps: [], cloud_apps: [], backups: [],
      last_report: { report_id: '', succeeded: [], skipped: [] },
      settings: { backup_mode: 'local_cloud' }, rclone: { configured: false, remotes: [] }
    },

    init() {
      this.$watch('tab', v => sessionStorage.setItem('cbm_tab', v));
      this.embedInit();
      // Show the page from the server's cached cloud list first (fast), then ask the cloud
      // (rclone lists the remote, several seconds on Google Drive) and update in place.
      this.load(false).then(() => { this.load(true, true); this.preloadSettings(); });
      window.CBM_CLOSE_SETTINGS = () => this.closeSettings();
      document.addEventListener('visibilitychange', () => { if (!document.hidden && this.loaded) this.load(false); });
      // Back from Settings: Safari shows this page from its page cache; refresh the data (settings may have changed).
      window.addEventListener('pageshow', (e) => { if (e.persisted && this.loaded) this.load(false); });
    },

    // ---------- Settings sheet ----------
    settingsFrame(src) {
      let host = document.getElementById('settingsSheet');
      if (!host) {
        host = document.createElement('div');
        host.id = 'settingsSheet'; host.className = 'settings-sheet'; host.setAttribute('aria-hidden', 'true');
        const f = document.createElement('iframe');
        f.title = this.t('settings'); f.src = src || 'settings';
        host.appendChild(f); document.body.appendChild(host);
      }
      return host;
    },
    preloadSettings() {
      const go = () => { if (!document.getElementById('settingsSheet')) this.settingsFrame('settings'); };
      (window.requestIdleCallback || ((cb) => setTimeout(cb, 1200)))(go, { timeout: 2500 });
    },
    openSettings(hash = '') {
      const fresh = !document.getElementById('settingsSheet');
      const host = this.settingsFrame('settings' + (hash ? '#' + hash : ''));
      const f = host.querySelector('iframe');
      if (!fresh) { try { f.contentWindow.CBM_SETTINGS_OPEN && f.contentWindow.CBM_SETTINGS_OPEN(hash); } catch (e) {} }
      host.setAttribute('aria-hidden', 'false');
      requestAnimationFrame(() => { host.classList.add('is-open'); document.documentElement.classList.add('sheet-open'); });
      setTimeout(() => { try { f.focus(); } catch (e) {} }, 380);
    },
    closeSettings() {
      const host = document.getElementById('settingsSheet');
      if (!host) return;
      host.classList.remove('is-open'); document.documentElement.classList.remove('sheet-open');
      host.setAttribute('aria-hidden', 'true');
      // Settings may have changed the look, the language or the data shown here.
      window.CBM_APPLY_UI(); this.lang = CBM_I18N.lang(); document.documentElement.lang = this.lang;
      this.load(false);
    },

    // ---------- data ----------
    async load(refreshCloud, background) {
      if (background) this.cloudSyncing = true;
      try {
        const out = await CBM_API('api/overview' + (refreshCloud ? '?refresh_cloud=true' : ''));
        this.data = out;
        if (!this.loaded) window.dispatchEvent(new Event('cbm:ready'));
        this.loaded = true;
        if (!background) { // the cloud refresh right after must not reopen the report or the task card
          if (out.last_report && out.last_report.unread_by_admin && !(out.task && out.task.active)) this.reportOpen = true;
          if (out.task && out.task.active) { this.task = out.task; this.poll(); }
        }
      } catch (e) {
        window.dispatchEvent(new Event('cbm:ready'));
        if (!background) this.showToast(e.message, 'error');
      } finally { if (background) this.cloudSyncing = false; }
    },
    async refresh() {
      this.refreshing = true;
      try { await this.load(true); } finally { setTimeout(() => { this.refreshing = false; }, 250); }
    },
    headerSummary() {
      const r = this.data.last_report;
      if (!r || !r.report_id) return this.t('subtitle');
      const ok = (r.succeeded || []).length, skip = (r.skipped || []).length;
      if (this.lang === 'vi') return skip ? `Đã lưu ${ok}, bỏ qua ${skip} · Xem báo cáo` : `Đã lưu ${ok} app · ${this.relTime(r.timestamp)}`;
      return skip ? `${ok} saved, ${skip} skipped · View report` : `${ok} apps saved · ${this.relTime(r.timestamp)}`;
    },
    modeLabel(m) { return this.t('mode_' + (m || 'local')); },
    runningCount() { return this.data.containers.filter(c => c.status === 'running').length; },
    appIcon(name) { return CBM_ICON(name).icon; },
    tileStyle(name) { const c = CBM_ICON(name).c; return `background: linear-gradient(145deg, ${c[0]}, ${c[1]})`; },

    filteredContainers() {
      const q = this.search.trim().toLowerCase();
      if (!q) return this.data.containers;
      return this.data.containers.filter(c => c.name.toLowerCase().includes(q) || (c.image || '').toLowerCase().includes(q));
    },
    // Size of the newest snapshot of an app (shown next to "2 h ago" on the app row)
    latestSize(name) {
      let best = null;
      for (const b of this.data.backups) if (b.app_name === name && (!best || b.version_id > best.version_id)) best = b;
      return best ? best.size_mb : 0;
    },

    // ---------- per-app settings ----------
    appCfgSummary(name) {
      const c = (this.data.apps_config || {})[name] || {};
      const auto = !((this.data.settings.excluded_auto_apps || []).includes(name));
      const parts = [];
      if (!auto) parts.push(this.lang === 'vi' ? 'Không tự động' : 'Not scheduled');
      if (c.stop_during_backup) parts.push(this.lang === 'vi' ? 'Dừng khi sao lưu' : 'Stops during backup');
      if ((c.excludes || []).length) parts.push((this.lang === 'vi' ? 'Loại trừ ' : 'Excludes ') + c.excludes.length);
      if (c.pre_cmd || c.post_cmd) parts.push(this.lang === 'vi' ? 'Có lệnh trước/sau' : 'Hooks');
      if (c.retention_count) parts.push((this.lang === 'vi' ? 'Giữ ' : 'Keep ') + c.retention_count);
      return parts.join(' · ') || (this.lang === 'vi' ? 'Theo cài đặt chung' : 'Using global settings');
    },
    async openAppSettings(name) {
      try {
        const c = await CBM_API('api/apps/' + encodeURIComponent(name) + '/settings');
        this.ap = { open: true, name, busy: false, f: { ...c, excludesText: (c.excludes || []).join('\n') } };
      } catch (e) { this.showToast(e.message, 'error'); }
    },
    async saveAppSettings() {
      const f = this.ap.f;
      const body = { stop_during_backup: !!f.stop_during_backup, auto: !!f.auto, pre_cmd: f.pre_cmd || '', post_cmd: f.post_cmd || '',
        retention_count: Number(f.retention_count || 0), excludes: (f.excludesText || '').split('\n').map(x => x.trim()).filter(Boolean) };
      this.ap.busy = true;
      try {
        await CBM_API('api/apps/' + encodeURIComponent(this.ap.name) + '/settings', { method: 'POST', body });
        this.ap.open = false;
        this.showToast(this.t('apSaved'));
        await this.load(false);
      } catch (e) { this.showToast(e.message, 'error'); } finally { this.ap.busy = false; }
    },

    groupedBackups() {
      const groups = {};
      for (const b of this.data.backups || []) {
        if (this.filterApp !== 'ALL' && b.app_name !== this.filterApp) continue;
        const g = groups[b.app_name] || (groups[b.app_name] = { ...b, versions: [], on_ssd: false, on_cloud: false, encrypted: false });
        g.versions.push(b);
        g.on_ssd = g.on_ssd || !!b.on_ssd;
        g.on_cloud = g.on_cloud || !!b.on_cloud;
        g.encrypted = g.encrypted || !!b.encrypted;
      }
      return Object.values(groups);
    },

    // ---------- selection ----------
    toggleSelectMode() { this.selectMode = !this.selectMode; this.selected = []; },
    toggleSelected(name) { this.selected = this.selected.includes(name) ? this.selected.filter(x => x !== name) : [...this.selected, name]; },
    toggleSelectAll() {
      const all = this.filteredContainers().map(c => c.name);
      this.selected = this.selected.length === all.length ? [] : all;
    },

    // ---------- tasks ----------
    startTask(title, detail) {
      this.task = { active: true, title, detail, progress: 5, status: 'running' };
      this.poll();
    },
    poll() {
      clearInterval(this.pollTimer);
      this.taskMin = false;
      this.pollTimer = setInterval(async () => {
        try {
          const st = await CBM_API('api/task-status');
          this.task = st;
          if (!st.active) {
            clearInterval(this.pollTimer); this.pollTimer = null;
            if (st.status === 'completed') this.showToast(this.tr(st.title) + (st.detail ? ' — ' + this.tr(st.detail) : ''));
            else if (st.status === 'cancelled') this.showToast(st.title, 'error');
            else if (st.status === 'error' || st.status === 'needs_confirm') this.showToast(st.detail || st.title, 'error');
            await this.load(false);
            // stopped before anything changed: show why and let the user go on
            if (st.status === 'needs_confirm' && this.rs.snap) Object.assign(this.rs, { open: true, missing: st.detail, allowMissing: false });
          }
        } catch (e) { clearInterval(this.pollTimer); this.pollTimer = null; }
      }, 1000);
    },
    async cancelTask() {
      try {
        await CBM_API('api/task/cancel', { method: 'POST' });
        this.task.active = false;
        this.showToast(this.t('taskCancelled'), 'error');
        await this.load(false);
      } catch (e) { this.showToast(e.message, 'error'); }
    },
    async runBackup(name) {
      try {
        await CBM_API('api/backup/' + encodeURIComponent(name), { method: 'POST' });
        this.startTask(this.t('backup') + '…', name === 'ALL' ? this.t('allApps') : name);
      } catch (e) { this.showToast(e.message, 'error'); }
    },
    async runSelectedBackups() {
      const names = [...this.selected];
      if (!names.length) return;
      this.selectMode = false; this.selected = [];
      try {
        await CBM_API('api/backup-batch', { method: 'POST', body: { app_names: names } });
        this.startTask(this.t('backup') + '…', names.join(', '));
      } catch (e) { this.showToast(e.message, 'error'); }
    },

    // ---------- report ----------
    async ackReport() {
      this.reportOpen = false;
      if (this.data.last_report && this.data.last_report.unread_by_admin) {
        this.data.last_report.unread_by_admin = false;
        try { await CBM_API('api/report/ack', { method: 'POST' }); } catch (e) {}
      }
    },

    // ---------- cloud push / pull ----------
    async openCloud(mode) {
      Object.assign(this.cloud, { open: true, mode, target: 'ALL', apps: mode === 'push' ? (this.data.ssd_apps || []) : (this.data.cloud_apps || []), loading: mode === 'pull' });
      if (mode === 'pull') {
        try { this.cloud.apps = (await CBM_API('api/cloud/apps')).apps || []; } catch (e) {} finally { this.cloud.loading = false; }
      }
    },
    async confirmCloud() {
      const { mode, target } = this.cloud;
      this.cloud.open = false;
      try {
        await CBM_API(mode === 'push' ? 'api/cloud/sync-up' : 'api/cloud/pull-catalog', { method: 'POST', body: { app_name: target } });
        this.startTask(mode === 'push' ? this.t('pushTitle') : this.t('pullTitle'), target === 'ALL' ? this.t('allApps') : target);
      } catch (e) { this.showToast(e.message, 'error'); }
    },

    // ---------- restore ----------
    openRestore(group, versionId) {
      const versions = group.versions || [group];
      const snap = versions.find(v => v.version_id === versionId) || versions[0];
      Object.assign(this.rs, {
        open: true, versions, snap, versionId: snap.version_id, source: snap.on_ssd ? 'ssd' : 'cloud',
        recreate: localStorage.getItem('cbm_recreate') === 'true', allowUnverified: false, missing: '', allowMissing: false
      });
    },
    onRestoreVersion() {
      const s = this.rs.versions.find(v => v.version_id === this.rs.versionId);
      if (!s) return;
      this.rs.snap = s; this.rs.allowUnverified = false; this.rs.missing = ''; this.rs.allowMissing = false;
      if (this.rs.source === 'ssd' && !s.on_ssd) this.rs.source = 'cloud';
      else if (this.rs.source === 'cloud' && !s.on_cloud) this.rs.source = 'ssd';
    },
    async confirmRestore() {
      const { snap, source, recreate, allowUnverified, allowMissing } = this.rs;
      if (!snap) return;
      this.rs.open = false;
      localStorage.setItem('cbm_recreate', String(recreate));
      try {
        await CBM_API('api/restore', { method: 'POST', body: { app_name: snap.app_name, version_id: snap.version_id, source, recreate_container: recreate, allow_unverified: allowUnverified, allow_missing: allowMissing } });
        this.startTask(this.t('restore') + ' ' + snap.app_name + '…', snap.timestamp_str + ' (' + source.toUpperCase() + ')');
      } catch (e) { this.showToast(e.message, 'error'); }
    },

    // ---------- delete ----------
    openDelete(group, versionId) {
      const many = (group.versions || []).length > 1;
      Object.assign(this.del, { open: true, group, busy: false, versionId: versionId || (many ? 'ALL' : group.versions[0].version_id) });
    },
    delTotal() { return (this.del.group?.versions || []).reduce((a, v) => a + Number(v.size_mb || 0), 0); },
    delSnap() {
      const g = this.del.group;
      if (!g) return {};
      if (this.del.versionId === 'ALL') return { on_ssd: g.on_ssd, on_cloud: g.on_cloud };
      return g.versions.find(v => v.version_id === this.del.versionId) || {};
    },
    async confirmDelete(target) {
      const g = this.del.group, vid = this.del.versionId;
      if (!g || !vid || this.del.busy) return;
      this.del.busy = true;
      try {
        const r = await CBM_API(`api/backup/${encodeURIComponent(g.app_name)}/${encodeURIComponent(vid)}?target=${target}`, { method: 'DELETE' });
        this.del.open = false;
        if (r.status === 'half_deleted') this.showToast(this.t('halfDeleted'), 'error');
        else if (r.status === 'delete_failed') this.showToast(this.t('deleteFailed'), 'error');
        else this.showToast(vid === 'ALL' ? this.t('deletedAll') + g.app_name : this.t('deleted'));
        await this.load(false);
      } catch (e) { this.showToast(e.message, 'error'); } finally { this.del.busy = false; }
    }
  });
};
