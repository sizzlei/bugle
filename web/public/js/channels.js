// web/public/js/channels.js — 채널 관리 화면: 표 검색 · 수정 모달 채우기
// 모달 여닫기는 argus.js(data-ag-open / data-ag-close)가 한다. 여기서는 열리기 직전에 폼을 채운다.

// 표 검색 — textClass 요소(없으면 두 번째 칸)의 글자로 행을 거른다.
function setupTableSearch(inputId, tableBodyId, textClass) {
    const searchInput = document.getElementById(inputId);
    const tableBody = document.getElementById(tableBodyId);
    if (!searchInput || !tableBody) return;

    searchInput.addEventListener('input', function () {
        const term = this.value.toLowerCase();
        Array.prototype.forEach.call(tableBody.rows, function (row) {
            let el = row.querySelector(textClass);
            if (!el && row.cells.length > 1) el = row.cells[1];
            if (!el) return;
            row.hidden = (el.textContent || '').toLowerCase().indexOf(term) === -1;
        });
    });
}

// 수정 모달 — [data-ag-open=modalId] 버튼의 data-* 값으로 폼 action · 입력값을 채운다.
// argus.js 의 document 클릭 리스너보다 먼저 돌도록 캡처 단계에 건다.
function setupEditModal(modalId, formSelector, actionUrlPrefix, idAttribute, inputMap) {
    const modal = document.getElementById(modalId);
    if (!modal) return;
    document.addEventListener('click', function (e) {
        const button = e.target.closest('[data-ag-open="' + modalId + '"]');
        if (!button) return;
        const form = modal.querySelector(formSelector) || (modal.matches(formSelector) ? modal : null);
        const id = button.getAttribute(idAttribute);
        if (form) form.action = actionUrlPrefix + id;
        for (const sel in inputMap) {
            const input = modal.querySelector(sel);
            if (input) input.value = button.getAttribute(inputMap[sel]) || '';
        }
    }, true);
}

document.addEventListener('DOMContentLoaded', function () {
    setupTableSearch('groupSearchInput', 'groupMappingTableBody', '.group-name');
    setupTableSearch('channelSearchInput', 'channelMappingTableBody', '.channel-name');

    setupEditModal('editGroupModal', '#groupEditForm', '/channels/groups/edit/', 'data-group-id', {
        '#edit_group_name_modal': 'data-group-name',
        '#edit_group_desc_modal': 'data-group-desc'
    });
    setupEditModal('editDetailModal', '#detailEditForm', '/channels/details/edit/', 'data-detail-id', {
        '#edit_detail_name_modal': 'data-detail-name',
        '#edit_detail_id_modal': 'data-detail-slackid'
    });
});
