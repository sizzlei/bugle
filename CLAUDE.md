# Harbinger — Claude Code 작업 규칙

Slack 공지 스케줄러입니다 (Go + Fiber + `html/template` + htmx). 화면 스크립트는 바닐라 JS 이고 Alpine.js 는 쓰지 않습니다.

## UI / 디자인 시스템

이 서비스의 화면은 **Argus CSS Framework** (`web/public/vendor/argus.min.css`, 원본은 `$AG` = `~/Desktop/develop/argus-css-framework`) 로 그립니다. 현재 벤더링한 버전은 `web/public/vendor/argus.VERSION` 에 기록되어 있습니다.

- 새 화면·수정 화면은 모두 `ag-` 클래스로 작성합니다. Bootstrap · Tailwind 클래스와 인라인 style(색 · 간격 · 표시 여부)은 쓰지 않습니다. 숨김은 `hidden` 속성, 스크롤 상한은 `ag-scroll-y--sm/--md/--lg` 입니다.
- 색상·간격·라운드는 CSS 변수(`--ag-*`)만 씁니다. hex/rgb 리터럴은 금지입니다. 메인 색은 `web/public/vendor/themes/violet.min.css` — `argus.min.css` 다음 줄에 `<link>` 합니다.
- **라이트 테마가 기본입니다.** 레이아웃 `<head>` 의 nonce 시드 스크립트가 `harbinger_theme` 쿠키(서버가 사용자 선호로 심음)를 `localStorage.ag-theme` 로 옮기고, 둘 다 없으면 `light` 를 넣어 첫 페인트 전에 `data-theme` 를 적용합니다. 토글(`[data-ag-theme-toggle]`)을 누르면 쿠키와 `POST /api/me/theme` 로 저장합니다. 설치 화면(`setup.html`)은 `theme_init.js` 를 씁니다.
- 레이아웃은 **`ag-app ag-app--sidebar ag-app--fluid`** 입니다. 사이드바 접힘 · 모바일 열림 · 그룹 접힘 상태 저장은 `argus.js` 가 합니다. 메뉴 활성 표시는 `data-nav` 로 레이아웃 스크립트가 붙입니다.
- 사용자 메뉴 · 로그아웃 · 테마 토글은 상단 바 `.ag-topbar__actions` 의 `.ag-user` 드롭다운입니다. 로그아웃은 `POST /auth/logout` 폼(`#logoutForm`)이라 링크로 바꾸지 않습니다.
- 화면 래퍼는 `<div class="ag-page">`, 페이지 제목은 `<h1>` 하나(아이콘 없음), 카드 제목은 `<h2 class="ag-card__title">`. 목록 화면은 머리 → `.ag-stat-card` 요약 → `.ag-card--flush` 안에 필터 머리(`.ag-card__head`) + `.ag-table--dense` 입니다. 행 작업 열은 `th.ag-td--actions > .ag-sr-only` 와 `td.ag-td--actions > .ag-cluster.ag-cluster--nowrap`(줄바꿈 없는 버튼 묶음, 2.0.5).
- 인증 화면(로그인 · 가입 · OTP · 본인 확인)과 설치 화면은 `.ag-auth.ag-auth--landing` 이고 `argus.auth-landing.min.css` 를 함께 로드합니다.
- 모달은 `<dialog class="ag-modal">` 이고 넓은 것은 `ag-modal--lg`(860) · `--xl`(1100, 템플릿 작성)입니다. `data-ag-open` / `data-ag-close` 로 엽니다. 열리기 직전에 값을 채워야 하면 캡처 단계 click 리스너(`channels.js`)나 `ag:overlay-open` 이벤트(`templates.html`)를 씁니다. 탭은 `[data-ag-tabs]` + `data-ag-tab` / `data-ag-panel`, 펼침 행은 `data-ag-expand` + `tr.ag-tr--expand`.
- 토스트는 레이아웃의 `#toastStack` 입니다. 서버 플래시(FlashSuccess/FlashError)는 서버가 그리고, `harbinger-toast` 커스텀 이벤트(`{level, message}`, htmx 는 `HX-Trigger`)는 `AG.toast` 로 띄웁니다(2.0.5 부터 메시지를 textContent 로 넣음). 브라우저 `alert` 는 쓰지 않습니다.
- 확인이 필요한 폼은 `data-confirm="문구"` 를 답니다(레이아웃 스크립트가 submit 캡처에서 `confirm` 을 띄움).
- 공지 목록 행 미리보기는 `.ag-popover--follow` + 행의 `data-ag-popover-follow="noticePopover"` 입니다. 위치 · 표시 · ESC · 스크롤 닫기는 argus.js 가 하고, 화면 스크립트는 내용만 채웁니다.
- Slack 미리보기는 `slack_preview.js`(`HarbingerSlackPreview.render`)가 `.ag-slack__*` 마크업을 만듭니다. 감싸는 쪽은 `.ag-slack`(스티키) 또는 `.ag-slack--static`.
- 아이콘은 Phosphor regular `ph` · `ph-duotone`, 알림 아이콘만 `ph-fill`. `ph-bold` 는 쓰지 않습니다. self-host(`web/public/vendor/phosphor/`).
- 폰트는 `web/public/fonts/fonts.css`(Manrope · Noto Sans KR · JetBrains Mono) self-host. Google Fonts · CDN 링크를 넣지 않습니다.
- 목록은 서버 렌더라 빈 상태(`.ag-empty`)를 모든 표에 둡니다. fetch 로 그리는 영역을 새로 만들면 로딩(`.ag-skeleton-rows`) · 실패(`.ag-empty--error` + 다시 시도)도 함께 설계합니다.
- 컴포넌트가 없으면 이 저장소에서 CSS 를 즉흥으로 만들지 말고 프레임워크에 추가한 뒤 가져옵니다. 보고는 **클래스명 · 어떤 화면 몇 곳 · 지금 어떻게 보이는지** 한 문단으로 적습니다. 디자인 판단은 `$AG/docs/principles.md` 가 기준입니다.

## CSP

- `script-src 'self' 'nonce-…'` 입니다. 인라인 `<script>` 에는 `nonce="{{.cspNonce}}"` 를 붙이고, `onclick` 같은 인라인 이벤트 속성은 쓰지 않습니다. 설치 화면은 nonce 없이 정적으로 내려가므로 인라인 스크립트를 두지 않습니다(`setup.js`).
- htmx 는 레이아웃 끝에서 로드됩니다. 화면 스크립트에서 `htmx.*` 를 부를 때는 `DOMContentLoaded` 뒤에 부릅니다.

## 프레임워크 업데이트

```sh
AG=~/Desktop/develop/argus-css-framework
cp $AG/dist/{argus.min.css,argus.js,argus.charts.js,argus.auth-landing.min.css} web/public/vendor/
cp $AG/dist/themes/violet.min.css web/public/vendor/themes/
cp $AG/dist/VERSION web/public/vendor/argus.VERSION
```

변경 내역은 `$AG/CHANGELOG.md` 입니다. 에셋은 `go:embed` 가 아니라 이미지의 `web/public` 복사본에서 읽으므로 CSS/JS/템플릿만 고쳐도 이미지를 다시 빌드해야 운영에 반영됩니다.

## 확인

화면을 바꾼 뒤에는 1440px 라이트 · 다크와 400px 스크린샷으로 확인합니다. 400px 에서 페이지 가로 스크롤이 없어야 하고, 표는 `.ag-table-wrap` 안에서만 스크롤합니다. 콘솔 오류 · CSP 위반이 0 이어야 합니다. 사용한 `ag-` 클래스는 vendor CSS 와 대조합니다(동적 클래스 문자열 포함).
