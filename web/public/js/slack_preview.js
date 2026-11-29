/* ============================================================
   Harbinger Slack Block Kit 미리보기 렌더러
   ------------------------------------------------------------
   Slack 100% 동일 렌더는 불가능 (Block Kit 사양은 Slack이 비공개 영역도 있음).
   다만 운영자가 메시지 톤을 가늠할 수 있을 정도의 충실한 근사 렌더.
   지원: section(mrkdwn/plain_text), header, divider, context, image, actions, fields
   ============================================================ */

(function (global) {
    'use strict';

    // ----- mrkdwn → HTML (Slack 서브셋) -----
    // Slack mrkdwn은 일반 마크다운과 다름:
    //   *bold* (NOT **bold**)
    //   _italic_
    //   ~strike~
    //   `code`, ```block code```
    //   <URL|label>, <URL>, <!here>, <!channel>, <@USER>
    //   \n → <br>
    function escapeHtml(s) {
        if (s == null) return '';
        return String(s)
            .replace(/&/g, '&amp;')
            .replace(/</g, '&lt;')
            .replace(/>/g, '&gt;')
            .replace(/"/g, '&quot;')
            .replace(/'/g, '&#39;');
    }

    // 줄바꿈 + 줄 앞 들여쓰기 보존.
    // HTML 은 연속 공백을 합쳐 표시하므로, 라인 앞 공백을 &nbsp; 로 치환해
    // 마크다운 하위 리스트의 들여쓰기가 미리보기에서도 보이도록 한다.
    function joinLinesPreservingIndent(html) {
        return html.split('\n').map(function (line) {
            return line.replace(/^[ \t]+/, function (lead) {
                let out = '';
                for (let i = 0; i < lead.length; i++) {
                    out += lead[i] === '\t' ? '&nbsp;&nbsp;&nbsp;&nbsp;' : '&nbsp;';
                }
                return out;
            });
        }).join('<br>');
    }

    // Harbinger 변수 (<title>, <content>, <refer>, ...) 를 보라색 칩으로 변환.
    // mrkdwn / plain_text 양쪽에서 동일하게 적용.
    function renderPlaceholders(html) {
        return html.replace(/&lt;([a-zA-Z_][a-zA-Z0-9_]*)&gt;/g, function (_, name) {
            return '<span class="ag-slack__placeholder">&lt;' + name + '&gt;</span>';
        });
    }

    function renderMrkdwn(text) {
        if (!text) return '';
        let html = escapeHtml(text);

        // 코드 블록 (```...```) — 먼저 매치해서 내부 변환 회피
        html = html.replace(/```([\s\S]+?)```/g, function (_, code) {
            return '<pre class="ag-slack__code">' + code.trim() + '</pre>';
        });

        // 인라인 코드
        html = html.replace(/`([^`\n]+)`/g, '<code class="ag-slack__inline-code">$1</code>');

        // 링크 <URL|label> / <URL>
        html = html.replace(/&lt;(https?:\/\/[^|&]+)\|([^&]+)&gt;/g,
            '<a href="$1" target="_blank" rel="noopener">$2</a>');
        html = html.replace(/&lt;(https?:\/\/[^&|]+)&gt;/g,
            '<a href="$1" target="_blank" rel="noopener">$1</a>');

        // 멘션
        html = html.replace(/&lt;!here&gt;/g,    '<span class="ag-slack__mention">@here</span>');
        html = html.replace(/&lt;!channel&gt;/g, '<span class="ag-slack__mention">@channel</span>');
        html = html.replace(/&lt;!everyone&gt;/g,'<span class="ag-slack__mention">@everyone</span>');
        html = html.replace(/&lt;@([A-Z0-9]+)&gt;/g, '<span class="ag-slack__mention">@$1</span>');
        html = html.replace(/&lt;#([A-Z0-9]+)\|([^&]+)&gt;/g, '<span class="ag-slack__mention">#$2</span>');

        // 굵게/이탤릭/취소선 (관대한 규칙)
        // - *bold*  : 가장 가까운 매칭, 안에 *나 줄바꿈은 못 들어옴
        // - _italic_: 단어 경계만 체크 (영숫자가 양옆이면 식별자로 간주해서 무시)
        // - ~strike~: 단순 매칭
        html = html.replace(/\*([^*\n]+?)\*/g, '<strong>$1</strong>');
        html = html.replace(/(^|[^A-Za-z0-9_])_([^_\n]+?)_(?=[^A-Za-z0-9_]|$)/g, '$1<em>$2</em>');
        html = html.replace(/~([^~\n]+?)~/g, '<del>$1</del>');

        // 변수 칩
        html = renderPlaceholders(html);

        // 줄바꿈 + 줄 앞 들여쓰기 보존
        html = joinLinesPreservingIndent(html);

        return html;
    }

    // plain_text 도 변수 칩과 줄바꿈은 적용 (Block Kit 의 header 가 항상 plain_text)
    function renderPlainText(text) {
        if (!text) return '';
        let html = escapeHtml(text);
        html = renderPlaceholders(html);
        return joinLinesPreservingIndent(html);
    }

    function renderTextObject(obj) {
        if (!obj) return '';
        if (typeof obj === 'string') return renderMrkdwn(obj); // 관대한 폴백
        if (obj.type === 'mrkdwn')    return renderMrkdwn(obj.text || '');
        if (obj.type === 'plain_text') return renderPlainText(obj.text || '');
        // 알 수 없는 타입은 escape 만 + 변수 칩
        return renderPlainText(obj.text || '');
    }

    // ----- 개별 블록 렌더 -----
    function renderSection(block) {
        let html = '<div class="ag-slack__block ag-slack__section">';
        if (block.text) {
            html += '<div class="ag-slack__text">' + renderTextObject(block.text) + '</div>';
        }
        if (Array.isArray(block.fields) && block.fields.length) {
            html += '<div class="ag-slack__fields">';
            block.fields.forEach(function (f) {
                html += '<div class="ag-slack__field">' + renderTextObject(f) + '</div>';
            });
            html += '</div>';
        }
        if (block.accessory && block.accessory.type === 'image' && block.accessory.image_url) {
            html += '<img class="ag-slack__accessory" src="' + escapeHtml(block.accessory.image_url) + '" alt="' + escapeHtml(block.accessory.alt_text || '') + '">';
        }
        html += '</div>';
        return html;
    }

    function renderHeader(block) {
        return '<div class="ag-slack__block ag-slack__header">' + renderTextObject(block.text) + '</div>';
    }

    function renderDivider() {
        return '<div class="ag-slack__block ag-slack__divider"></div>';
    }

    function renderContext(block) {
        let html = '<div class="ag-slack__block ag-slack__context">';
        if (Array.isArray(block.elements)) {
            block.elements.forEach(function (el) {
                if (el.type === 'image' && el.image_url) {
                    html += '<img class="ag-slack__ctx-img" src="' + escapeHtml(el.image_url) + '" alt="' + escapeHtml(el.alt_text || '') + '">';
                } else if (el.type === 'mrkdwn' || el.type === 'plain_text') {
                    html += '<span class="ag-slack__ctx-text">' + renderTextObject(el) + '</span>';
                }
            });
        }
        html += '</div>';
        return html;
    }

    function renderImage(block) {
        let html = '<div class="ag-slack__block ag-slack__image-block">';
        if (block.title) html += '<div class="ag-slack__image-title">' + renderTextObject(block.title) + '</div>';
        if (block.image_url) html += '<img class="ag-slack__image" src="' + escapeHtml(block.image_url) + '" alt="' + escapeHtml(block.alt_text || '') + '">';
        html += '</div>';
        return html;
    }

    function renderActions(block) {
        let html = '<div class="ag-slack__block ag-slack__actions">';
        if (Array.isArray(block.elements)) {
            block.elements.forEach(function (el) {
                if (el.type === 'button') {
                    const label = el.text ? (el.text.text || '') : '';
                    const styleCls = el.style === 'primary' ? ' ag-slack__btn--primary' : (el.style === 'danger' ? ' ag-slack__btn--danger' : '');
                    html += '<button class="ag-slack__btn' + styleCls + '" type="button" disabled>' + escapeHtml(label) + '</button>';
                }
            });
        }
        html += '</div>';
        return html;
    }

    // rich_text 블록 — Slack Block Kit Builder 의 기본 출력 형식
    // elements[].type: rich_text_section / rich_text_list / rich_text_quote / rich_text_preformatted
    // 각 section.elements[].type: text(style?) / link / user / channel / emoji / broadcast
    function renderRichTextElement(el) {
        if (!el) return '';
        switch (el.type) {
            case 'text': {
                let t = escapeHtml(el.text || '');
                t = renderPlaceholders(t);
                const s = el.style || {};
                if (s.code)    t = '<code class="ag-slack__inline-code">' + t + '</code>';
                if (s.bold)    t = '<strong>' + t + '</strong>';
                if (s.italic)  t = '<em>' + t + '</em>';
                if (s.strike)  t = '<del>' + t + '</del>';
                return joinLinesPreservingIndent(t);
            }
            case 'link': {
                const label = escapeHtml(el.text || el.url || '');
                return '<a href="' + escapeHtml(el.url || '#') + '" target="_blank" rel="noopener">' + label + '</a>';
            }
            case 'emoji':
                return ':' + escapeHtml(el.name || '') + ':';
            case 'broadcast':
                return '<span class="ag-slack__mention">@' + escapeHtml(el.range || 'channel') + '</span>';
            case 'user':
                return '<span class="ag-slack__mention">@' + escapeHtml(el.user_id || '') + '</span>';
            case 'channel':
                return '<span class="ag-slack__mention">#' + escapeHtml(el.channel_id || '') + '</span>';
            default:
                return '';
        }
    }
    function renderRichTextSection(sec) {
        return (sec.elements || []).map(renderRichTextElement).join('');
    }
    function renderRichText(block) {
        let html = '<div class="ag-slack__block ag-slack__section"><div class="ag-slack__text">';
        (block.elements || []).forEach(function (sub) {
            switch (sub.type) {
                case 'rich_text_section':
                    html += '<div>' + renderRichTextSection(sub) + '</div>';
                    break;
                case 'rich_text_list': {
                    const tag = sub.style === 'ordered' ? 'ol' : 'ul';
                    html += '<' + tag + '>';
                    (sub.elements || []).forEach(function (li) {
                        html += '<li>' + renderRichTextSection(li) + '</li>';
                    });
                    html += '</' + tag + '>';
                    break;
                }
                case 'rich_text_quote':
                    html += '<blockquote>' +
                            renderRichTextSection(sub) + '</blockquote>';
                    break;
                case 'rich_text_preformatted':
                    html += '<pre class="ag-slack__code">' + renderRichTextSection(sub) + '</pre>';
                    break;
            }
        });
        html += '</div></div>';
        return html;
    }

    function renderBlock(block) {
        if (!block || !block.type) return '';
        switch (block.type) {
            case 'section':   return renderSection(block);
            case 'header':    return renderHeader(block);
            case 'divider':   return renderDivider();
            case 'context':   return renderContext(block);
            case 'image':     return renderImage(block);
            case 'actions':   return renderActions(block);
            case 'rich_text': return renderRichText(block);
            default:
                return '<div class="ag-slack__block ag-slack__unknown">지원되지 않는 블록 type: <code>' + escapeHtml(block.type) + '</code></div>';
        }
    }

    // ----- public 렌더 -----
    // input: JSON 문자열 (Block 배열)
    // opts: { botName, mentionText, contentTitle, plainBody, mode: 'PLAIN'|'ATTACHMENT' }
    function render(jsonStr, opts) {
        opts = opts || {};
        const botName = opts.botName || 'Harbinger';
        const mode = opts.mode || 'ATTACHMENT';
        const now = new Date();
        const timeStr = now.getHours().toString().padStart(2,'0') + ':' + now.getMinutes().toString().padStart(2,'0');

        let mentionHtml = '';
        if (opts.mentionText) {
            mentionHtml = '<div class="ag-slack__block ag-slack__section"><div class="ag-slack__text">' + renderMrkdwn(opts.mentionText) + '</div></div>';
        }

        let bodyHtml = '';
        let errorHtml = '';

        if (mode === 'PLAIN') {
            const text = (opts.contentTitle ? opts.contentTitle + '\n' : '') + (opts.plainBody || '');
            bodyHtml = '<div class="ag-slack__block ag-slack__section"><div class="ag-slack__text">' + renderMrkdwn(text) + '</div></div>';
        } else {
            // ATTACHMENT — JSON 파싱
            const trimmed = (jsonStr || '').trim();
            if (!trimmed) {
                bodyHtml = '<div class="ag-slack__empty">템플릿 JSON을 입력하면 미리보기가 표시됩니다.</div>';
            } else {
                try {
                    let parsed = JSON.parse(trimmed);
                    // 관용 처리: 사용자가 attachment wrapper({"Color":..., "blocks":[...]}) 또는
                    // {"blocks":[...]} 형태로 입력한 경우 .blocks 배열을 자동 추출.
                    if (!Array.isArray(parsed) && parsed && Array.isArray(parsed.blocks)) {
                        parsed = parsed.blocks;
                    }
                    if (!Array.isArray(parsed)) {
                        errorHtml = '<div class="ag-slack__error">JSON은 Block Kit 배열(<code>[ ... ]</code>) 형태여야 합니다. 입력하신 JSON 의 최상위는 객체로 보입니다.</div>';
                    } else {
                        bodyHtml = parsed.map(renderBlock).join('');
                    }
                } catch (e) {
                    errorHtml = '<div class="ag-slack__error">JSON 파싱 오류: ' + escapeHtml(e.message) + '</div>';
                }
            }
        }

        return (
            '<div class="ag-slack__message">' +
                '<div class="ag-slack__avatar">' + escapeHtml(botName.charAt(0).toUpperCase()) + '</div>' +
                '<div class="ag-slack__bubble">' +
                    '<div class="ag-slack__meta">' +
                        '<strong class="ag-slack__name">' + escapeHtml(botName) + '</strong>' +
                        '<span class="ag-slack__tag">앱</span>' +
                        '<span class="ag-slack__time">' + timeStr + '</span>' +
                    '</div>' +
                    (errorHtml ? errorHtml : (mentionHtml + bodyHtml)) +
                '</div>' +
            '</div>'
        );
    }

    global.HarbingerSlackPreview = { render: render };

})(window);
