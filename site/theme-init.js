(function () {
  var root = document.documentElement;
  try {
    var savedTheme = localStorage.getItem('cocogem-site-theme');
    var theme = savedTheme === 'light' || savedTheme === 'dark'
      ? savedTheme
      : (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark');
    root.setAttribute('data-theme', theme);
  } catch (err) {
    root.setAttribute('data-theme', 'dark');
  }

  try {
    var params = new URLSearchParams(window.location.search);
    var urlLang = params.get('lang');
    var savedLang = localStorage.getItem('cocogem-site-lang');
    var lang;
    if (urlLang === 'zh' || urlLang === 'en') {
      lang = urlLang;
    } else if (savedLang === 'zh' || savedLang === 'en') {
      lang = savedLang;
    } else {
      var navLang = (navigator.language || 'zh').toLowerCase();
      lang = navLang.startsWith('zh') ? 'zh' : 'en';
    }
    root.setAttribute('lang', lang === 'zh' ? 'zh-CN' : 'en');
    root.setAttribute('data-lang', lang);
  } catch (err) {
    root.setAttribute('lang', 'zh-CN');
    root.setAttribute('data-lang', 'zh');
  }
})();
