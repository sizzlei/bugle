// web/public/js/templates.js — 템플릿 화면: JSON 검증 · 정렬
// 오류 안내는 layout 의 토스트(harbinger-toast 이벤트)로 띄운다(브라우저 alert 를 쓰지 않는다).

// 오류 안내: 입력칸 아래 [data-json-error] 에 글자로 보여 준다. 열린 <dialog> 밖이면 토스트도 띄운다
// (모달 <dialog> 가 열려 있으면 페이지가 inert 라 토스트가 막 뒤에 깔린다).
function templateToast(textarea, message) {
    const err = textarea && textarea.closest('.ag-field') && textarea.closest('.ag-field').querySelector('[data-json-error]');
    if (err) { err.textContent = message; err.hidden = false; }
    if (textarea && textarea.closest('dialog[open]')) return;
    document.body.dispatchEvent(new CustomEvent('harbinger-toast', { detail: { level: 'error', message: message } }));
}

function markJson(textarea, ok) {
    const field = textarea.closest('.ag-field');
    if (field) field.classList.toggle('is-invalid', !ok);
    textarea.setAttribute('aria-invalid', ok ? 'false' : 'true');
    const err = field && field.querySelector('[data-json-error]');
    if (err && ok) { err.textContent = ''; err.hidden = true; }
}

function validateJson(textareaId) {
    const textarea = document.getElementById(textareaId);
    if (!textarea) return true;
    try {
        JSON.parse(textarea.value);
        markJson(textarea, true);
        return true;
    } catch (e) {
        markJson(textarea, false);
        return false;
    }
}

function formatJson(textareaId, quiet) {
    const textarea = document.getElementById(textareaId);
    if (!textarea) return;
    try {
        textarea.value = JSON.stringify(JSON.parse(textarea.value), null, 2);
        markJson(textarea, true);
        textarea.dispatchEvent(new Event('input'));
    } catch (e) {
        markJson(textarea, false);
        if (!quiet) templateToast(textarea, '유효하지 않은 JSON 이라 정렬할 수 없습니다.');
    }
}

function setupFormValidation(formId, textareaId) {
    const form = document.getElementById(formId);
    if (!form) return;
    form.addEventListener('submit', function (event) {
        if (!validateJson(textareaId)) {
            event.preventDefault();
            templateToast(document.getElementById(textareaId), 'JSON 형식이 올바르지 않습니다. 수정 후 다시 시도해 주세요.');
        }
    });
}

document.addEventListener('DOMContentLoaded', function () {
    const createBtn = document.getElementById('formatJsonBtnCreate');
    if (createBtn) createBtn.addEventListener('click', function () { formatJson('template_contents_modal'); });

    const editBtn = document.getElementById('formatJsonBtnEdit');
    if (editBtn) editBtn.addEventListener('click', function () { formatJson('template_contents'); });

    setupFormValidation('templateCreateForm', 'template_contents_modal');
    setupFormValidation('templateEditForm', 'template_contents');

    // 수정 화면은 열릴 때 JSON 을 정렬해 보여 준다
    if (editBtn) formatJson('template_contents', true);
});
