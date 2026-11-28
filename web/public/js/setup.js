// web/public/js/setup.js — Setup 위저드 (Setup 모드에서만 로드)
//
// 1회용 토큰은 URL 의 ?setup_token= 에서 읽어 API 호출 헤더(X-Setup-Token)로 보냅니다.
// 설치 계정 · 패스프레이즈는 이 페이지의 메모리에만 있고, 완료 후 입력칸을 비웁니다.
(function () {
    'use strict';

    const token = new URLSearchParams(location.search).get('setup_token') || '';
    const $ = (id) => document.getElementById(id);
    let dbState = '';

    function showError(message) {
        $('errorBox').textContent = message;
        $('errorBox').hidden = !message;
    }

    function goto(step) {
        showError('');
        document.querySelectorAll('.setup-step').forEach((el) => el.classList.toggle('is-active', el.id === 'step' + step));
        document.querySelectorAll('#steps span').forEach((el) => {
            const n = Number(el.dataset.step);
            el.classList.toggle('is-active', n === step);
            el.classList.toggle('is-done', n < step);
        });
        if (step === 3) renderSummary();
    }

    function payload() {
        return {
            endpoint: $('endpoint').value.trim(),
            port: Number($('port').value),
            database: $('database').value.trim(),
            user: $('user').value.trim(),
            password: $('password').value,
            install_user: $('install_user').value.trim(),
            install_password: $('install_password').value,
            create_service_account: $('create_service_account').checked,
            service_account_host: $('service_account_host').value.trim(),
            bootstrap_admin_email: $('bootstrap_admin_email').value.trim(),
            bootstrap_admin_name: $('bootstrap_admin_name').value.trim(),
            bootstrap_admin_organization: $('bootstrap_admin_organization').value.trim(),
            config_passphrase: $('config_passphrase').value,
        };
    }

    async function post(path, body) {
        const res = await fetch(path, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Setup-Token': token },
            body: JSON.stringify(body),
        });
        let data = {};
        try { data = await res.json(); } catch (e) { /* 본문 없음 */ }
        if (!res.ok || data.ok === false) throw new Error(data.message || ('요청 실패 (HTTP ' + res.status + ')'));
        return data;
    }

    function stateLabel() {
        return {
            empty: '빈 DB — 스키마 생성',
            missing: 'DB 없음 — DB · 스키마 생성',
            populated: '기존 스키마 사용',
        }[dbState] || dbState;
    }

    function renderSummary() {
        const p = payload();
        const rows = [
            ['메타DB', p.user + '@' + p.endpoint + ':' + p.port + '/' + p.database],
            ['DB 상태', stateLabel()],
            ['설치 계정', p.install_user ? p.install_user + ' (저장 안 함)' : '사용 안 함'],
            ['서비스 계정 생성', p.create_service_account ? "'" + p.user + "'@'" + (p.service_account_host || '%') + "' 생성 · DML 권한" : '하지 않음'],
            ['초기 관리자', p.bootstrap_admin_email],
            ['패스프레이즈', p.config_passphrase ? '입력값 사용' : '환경 변수 사용 (HARBINGER_CONFIG_PASSPHRASE)'],
        ];
        const dl = $('summary');
        dl.replaceChildren();
        rows.forEach(([k, v]) => {
            const dt = document.createElement('dt');
            dt.textContent = k;
            const dd = document.createElement('dd');
            dd.textContent = v;
            dl.append(dt, dd);
        });
    }

    $('create_service_account').addEventListener('change', (e) => { $('hostField').hidden = !e.target.checked; });
    document.querySelectorAll('[data-goto]').forEach((btn) => btn.addEventListener('click', () => goto(Number(btn.dataset.goto))));

    $('step1').addEventListener('submit', async (e) => {
        e.preventDefault();
        if (!e.target.reportValidity()) return;
        const btn = $('testBtn');
        btn.disabled = true;
        btn.textContent = '테스트 중...';
        showError('');
        try {
            const data = await post('/setup/api/test-db', payload());
            dbState = data.db_state;
            const box = $('dbState');
            box.className = 'alert mt-3 ' + (dbState === 'populated' ? 'alert-success' : 'alert-info');
            box.textContent = data.message;
            box.hidden = false;
            goto(2);
        } catch (err) {
            showError(err.message);
        } finally {
            btn.disabled = false;
            btn.textContent = '연결 테스트 후 다음';
        }
    });

    $('step2').addEventListener('submit', (e) => {
        e.preventDefault();
        const confirm = $('config_passphrase_confirm');
        const mismatch = $('config_passphrase').value !== confirm.value;
        confirm.classList.toggle('is-invalid', mismatch);
        if (mismatch || !e.target.reportValidity()) return;
        goto(3);
    });

    $('step3').addEventListener('submit', async (e) => {
        e.preventDefault();
        const btn = $('finalizeBtn');
        btn.disabled = true;
        $('backBtn').disabled = true;
        btn.textContent = '적용 중...';
        showError('');
        try {
            const data = await post('/setup/api/finalize', payload());
            ['install_user', 'install_password', 'password', 'config_passphrase', 'config_passphrase_confirm'].forEach((id) => { $(id).value = ''; });
            $('successBox').textContent = data.message + ' 다시 실행한 뒤 ' + data.admin_email + ' 로 로그인하세요.';
            $('successBox').hidden = false;
            btn.textContent = '완료';
        } catch (err) {
            showError(err.message);
            btn.disabled = false;
            $('backBtn').disabled = false;
            btn.textContent = 'Setup 완료';
        }
    });

    if (!token) showError('URL 에 setup_token 이 없습니다. 부팅 로그에 출력된 주소로 접속하세요.');
})();
