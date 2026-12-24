import { applyTranslations, getCurrentLang, getCurrentTheme, setTheme, t } from './i18n.js';

let activeShowcase = getCurrentTheme() === 'light' ? 'light' : 'dark';

function renderShowcase() {
  const lang = getCurrentLang();
  const desktopWrap = document.getElementById('desktop-showcase');
  const mobileWrap = document.getElementById('mobile-showcase');
  const img = document.getElementById('showcase-img');
  const urlLabel = document.getElementById('showcase-url');

  for (const btn of document.querySelectorAll('[data-showcase]')) {
    const isSelected = btn.getAttribute('data-showcase') === activeShowcase;
    btn.classList.toggle('active', isSelected);
    btn.setAttribute('aria-selected', String(isSelected));
  }

  if (activeShowcase === 'mobile') {
    if (desktopWrap) desktopWrap.style.display = 'none';
    if (mobileWrap) mobileWrap.classList.add('active');
    return;
  }

  if (desktopWrap) desktopWrap.style.display = '';
  if (mobileWrap) mobileWrap.classList.remove('active');

  const fileMap = {
    dark: 'conversation-dark.png',
    light: 'conversation-light.png',
    studio: 'studio-dark.png',
  };
  const labelMap = {
    dark: '127.0.0.1:8741 · workspace',
    light: '127.0.0.1:8741 · workspace (light)',
    studio: '127.0.0.1:8741 · studio',
  };
  const file = fileMap[activeShowcase] || fileMap.dark;
  if (img) {
    img.setAttribute('data-i18n-screenshot', file);
    img.setAttribute('src', `assets/screenshots/${lang}/${file}`);
  }
  if (urlLabel) {
    urlLabel.textContent = labelMap[activeShowcase] || labelMap.dark;
  }
}

function initTabs(selector, onSelect) {
  const buttons = Array.from(document.querySelectorAll(selector));
  for (const btn of buttons) {
    btn.addEventListener('click', () => {
      for (const item of buttons) {
        const active = item === btn;
        item.classList.toggle('active', active);
        item.setAttribute('aria-selected', String(active));
      }
      onSelect(btn);
    });
  }
}

function initCopyButtons() {
  for (const btn of document.querySelectorAll('[data-copy-target]')) {
    btn.addEventListener('click', async () => {
      const targetId = btn.getAttribute('data-copy-target');
      const code = targetId ? document.getElementById(targetId) : null;
      if (!code) return;
      try {
        await navigator.clipboard.writeText(code.textContent || '');
        const original = t('qs.copy');
        btn.textContent = t('qs.copied');
        window.setTimeout(() => {
          btn.textContent = original;
        }, 1600);
      } catch {
        // Fallback selection for non-secure or restricted contexts.
        const range = document.createRange();
        range.selectNodeContents(code);
        const sel = window.getSelection();
        sel?.removeAllRanges();
        sel?.addRange(range);
      }
    });
  }
}

function initMobileMenu() {
  const btn = document.getElementById('mobile-menu-btn');
  const drawer = document.getElementById('mobile-drawer');
  if (!btn || !drawer) return;
  btn.addEventListener('click', () => {
    const open = drawer.classList.toggle('open');
    btn.setAttribute('aria-expanded', String(open));
  });
  for (const link of drawer.querySelectorAll('a')) {
    link.addEventListener('click', () => {
      drawer.classList.remove('open');
      btn.setAttribute('aria-expanded', 'false');
    });
  }
}

function bootstrap() {
  setTheme(getCurrentTheme(), { persist: false });
  applyTranslations(getCurrentLang());
  renderShowcase();

  document.getElementById('theme-toggle')?.addEventListener('click', () => {
    const next = getCurrentTheme() === 'dark' ? 'light' : 'dark';
    setTheme(next);
    if (activeShowcase === 'dark' || activeShowcase === 'light') {
      activeShowcase = next;
      renderShowcase();
    }
  });

  document.getElementById('lang-toggle')?.addEventListener('click', () => {
    const next = getCurrentLang() === 'zh' ? 'en' : 'zh';
    applyTranslations(next);
    renderShowcase();
  });

  initTabs('[data-showcase]', (btn) => {
    activeShowcase = btn.getAttribute('data-showcase') || 'dark';
    renderShowcase();
  });

  initTabs('[data-feature]', (btn) => {
    const key = btn.getAttribute('data-feature');
    for (const panel of document.querySelectorAll('.feature-panel')) {
      panel.classList.toggle('active', panel.id === `panel-${key}`);
    }
  });

  initTabs('[data-qs]', (btn) => {
    const key = btn.getAttribute('data-qs');
    for (const panel of document.querySelectorAll('.qs-panel')) {
      panel.classList.toggle('active', panel.id === `qs-${key}`);
    }
  });

  initCopyButtons();
  initMobileMenu();
}

bootstrap();
