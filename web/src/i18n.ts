import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import en from './locales/en.json';

// English (India) only.
i18n.use(initReactI18next).init({
  resources: { 'en-IN': { translation: en }, en: { translation: en } },
  lng: 'en-IN',
  fallbackLng: 'en',
  interpolation: { escapeValue: false },
});

export default i18n;
