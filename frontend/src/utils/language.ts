export const languages = ['zh_CN', 'en_US', 'zh_HK', 'ru_RU', 'ja_JP', 'pt_BR', 'es_ES', 'id_ID', 'ko_KR', 'fr_FR'] as const;
export const languageLabels: Record<(typeof languages)[number], string> = {
  zh_CN: '简体中文',
  zh_HK: '繁體中文',
  en_US: 'English',
  ja_JP: '日本語',
  ru_RU: 'Русский',
  pt_BR: 'Português',
  es_ES: 'Español',
  id_ID: 'Bahasa Indonesia',
  ko_KR: '한국어',
  fr_FR: 'Français',
};

// 缺失 key 时的回退链：繁体优先回退简体；其他语言（ja/ru 等）优先回退英文，最终兜底 zh_CN
export const fallbackLng = {
  zh_HK: ['zh_CN'],
  default: ['en_US', 'zh_CN'],
};

function detectBrowserLanguage() {
  const browserLanguages = navigator.languages || [navigator.language];
  for (const browserLanguage of browserLanguages) {
    const lang = browserLanguage.toLowerCase();
    if (lang.startsWith('zh')) {
      return ['zh-tw', 'zh-hk', 'zh-mo'].includes(lang) ? 'zh_HK' : 'zh_CN';
    }
    if (lang.startsWith('ja')) return 'ja_JP';
    if (lang.startsWith('ru')) return 'ru_RU';
    if (lang.startsWith('fr')) return 'fr_FR';
    if (lang.startsWith('ko')) return 'ko_KR';
    if (lang.startsWith('id')) return 'id_ID';
    if (lang.startsWith('es')) return 'es_ES';
    if (lang.startsWith('pt')) return 'pt_BR';
    if (lang.startsWith('en')) return 'en_US';
  }
  return 'en_US';
}

export function getLanguage() {
  // Match the locale selected by the Vite development plugin.
  if (import.meta.env.DEV && import.meta.env.VITE_DEV_LOCALE !== 'all') {
    const devLocale = import.meta.env.VITE_DEV_LOCALE;
    return languages.find((entry) => entry === devLocale) || 'en_US';
  }
  const saved = localStorage.getItem('language');
  return languages.find((entry) => entry === saved) || detectBrowserLanguage();
}
