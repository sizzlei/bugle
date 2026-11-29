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
        $('errorBox').querySelector('p').textContent = message;
        $('errorBox').hidden = !message;
    }

    function goto(step) {
        showError('');
        ['step1', 'step2', 'step3', 'step4'].forEach((id) => { $(id).hidden = id !== 'step' + step; });
        document.querySelectorAll('#steps [data-step]').forEach((el) => {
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
            db_tls: $('db_tls').value,
            timezone: $('timezone').value.trim(),
            cookie_secure: $('cookie_secure').checked,
            slack_verify: $('slack_verify').checked,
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
            ['메타DB TLS', p.db_tls || '사용 안 함'],
            ['DB 상태', stateLabel()],
            ['설치 계정', p.install_user ? p.install_user + ' (저장 안 함)' : '사용 안 함'],
            ['서비스 계정 생성', p.create_service_account ? "'" + p.user + "'@'" + (p.service_account_host || '%') + "' 생성 · DML 권한" : '하지 않음'],
            ['초기 관리자', p.bootstrap_admin_email],
            ['패스프레이즈', p.config_passphrase ? '입력값 사용' : '환경 변수 사용 (HARBINGER_CONFIG_PASSPHRASE)'],
            ['서비스 시간대', p.timezone || 'Asia/Seoul'],
            ['HTTPS', p.cookie_secure ? '사용 (쿠키 Secure · HSTS)' : '사용 안 함'],
            ['Slack 본인 확인', p.slack_verify ? '켬' : '끔 (가입은 관리자 승인)'],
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
            box.className = 'ag-alert ' + (dbState === 'populated' ? 'ag-alert--good' : 'ag-alert--info');
            box.querySelector('p').textContent = data.message;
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
        $('confirmField').classList.toggle('is-invalid', mismatch);
        confirm.setAttribute('aria-invalid', mismatch ? 'true' : 'false');
        $('confirmError').hidden = !mismatch;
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
            // 설치 계정은 이 단계에서만 씁니다 — 화면 메모리에서도 지웁니다.
            ['install_user', 'install_password'].forEach((id) => { $(id).value = ''; });
            $('otpEmail').textContent = data.admin_email;
            $('otpQr').src = 'data:image/png;base64,' + data.qr_image;
            $('otpSecret').textContent = data.otp_secret;
            $('successBox').querySelector('p').textContent = data.message;
            $('successBox').hidden = false;
            goto(4);
            $('successBox').hidden = false;
            $('otp_code').focus();
        } catch (err) {
            showError(err.message);
        } finally {
            btn.disabled = false;
            $('backBtn').disabled = false;
            btn.textContent = '설치';
        }
    });

    // 설치가 끝나면 같은 포트에서 정상 모드가 뜰 때까지 기다렸다가 로그인 화면으로 옮깁니다.
    async function waitForService(url) {
        for (let i = 0; i < 60; i++) {
            await new Promise((r) => setTimeout(r, 1000));
            try {
                const res = await fetch('/health', { cache: 'no-store' });
                if (res.ok && (await res.text()).indexOf('OK') >= 0) { location.href = url; return; }
            } catch (e) { /* 전환 중 */ }
        }
        $('successBox').querySelector('p').textContent += ' 서비스가 응답하지 않습니다. 서버 로그를 확인한 뒤 ' + url + ' 로 접속하세요.';
    }

    $('step4').addEventListener('submit', async (e) => {
        e.preventDefault();
        if (!e.target.reportValidity()) return;
        const btn = $('otpBtn');
        btn.disabled = true;
        btn.textContent = '확인 중...';
        showError('');
        try {
            const data = await post('/setup/api/otp', { code: $('otp_code').value.trim() });
            ['password', 'config_passphrase', 'config_passphrase_confirm', 'otp_code'].forEach((id) => { $(id).value = ''; });
            $('otpQr').removeAttribute('src');
            $('otpSecret').textContent = '';
            $('successBox').querySelector('p').textContent = data.message;
            $('successBox').hidden = false;
            btn.textContent = '완료';
            waitForService(data.login_url || '/auth/login');
        } catch (err) {
            showError(err.message);
            btn.disabled = false;
            btn.textContent = '등록하고 설치 완료';
        }
    });

    if (!token) showError('URL 에 setup_token 이 없습니다. 부팅 로그에 출력된 주소로 접속하세요.');
})();
