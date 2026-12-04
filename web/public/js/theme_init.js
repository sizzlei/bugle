// web/public/js/theme_init.js — 첫 페인트 전에 저장된 테마를 적용합니다(FOUC 방지, 기본 라이트).
// CSP(script-src 'self')로 인라인 스크립트를 쓰지 않는 화면(Setup)에서 <head> 에 동기 로드합니다.
(function () {
    try { if (localStorage.getItem('ag-theme') === 'dark') document.documentElement.removeAttribute('data-theme'); } catch (e) {}
})();
