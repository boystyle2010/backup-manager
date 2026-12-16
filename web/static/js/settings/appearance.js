// Settings → Appearance (per device) and language. Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  accents: [
    { id: 'sky', hex: '#38bdf8' }, { id: 'violet', hex: '#8b5cf6' }, { id: 'pink', hex: '#ec4899' },
    { id: 'emerald', hex: '#10b981' }, { id: 'amber', hex: '#f59e0b' }
  ],
  // Same options as AppManager Pro (Settings → Appearance)
  textSizes: [{ id: 's', px: 12 }, { id: 'm', px: 15 }, { id: 'l', px: 18 }, { id: 'xl', px: 21 }],
  radii: [{ id: 'round', card: 22, btn: 9999 }, { id: 'soft', card: 14, btn: 7 }, { id: 'crisp', card: 4, btn: 2 }],   // Home OS UI_STYLES
  glassSliders: [{ k: 'blur', min: 0, max: 64, unit: 'px' }, { k: 'opacity', min: 4, max: 30, unit: '%' }],
  icons: [{ id: 'emerald', c: ['#3ee39a', '#047857'] }, { id: 'sky', c: ['#7dd3fc', '#0369a1'] }, { id: 'violet', c: ['#c4b5fd', '#6d28d9'] },
    { id: 'sunset', c: ['#fdba74', '#e11d48'] }, { id: 'graphite', c: ['#94a3b8', '#1e293b'] }],

  // ---------- appearance (device) ----------
  setUi(k, v) { this.ui[k] = v; this.applyUiDraft(); },
  applyUiDraft() { window.CBM_APPLY_UI(Object.assign(this.uiPrefs(), this.ui)); },
  uiChanged(k) { return this.ui[k] !== this.uiBase[k]; },
  uiChangedKeys() { return UI_KEYS.filter(k => this.uiChanged(k)); },

  setLang(l) { this.lang = l; const p = this.uiPrefs(); p.lang = l; localStorage.setItem('cbm_ui', JSON.stringify(p)); this.applyUiDraft(); document.documentElement.lang = l; }
}));
