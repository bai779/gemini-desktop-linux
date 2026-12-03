// @name Full-Width Chat
// @name:zh-CN 聊天界面全宽显示
// @name:zh-TW 聊天介面全寬顯示
// @description Expand Gemini chat messages, code blocks, and input area to full width
// @description:zh-CN 将 Gemini 聊天消息、代码块和输入框扩展为全宽显示
// @description:zh-TW 將 Gemini 聊天訊息、程式碼區塊與輸入框擴展為全寬顯示
// @target main

const CSS = `
chat-window-content,
chat-window-content.enable-luminous-content-width-update {
  --bard-chat-window-content-width-default: 100% !important;
  --bard-chat-window-max-width-default: 100% !important;
}

.conversation-container,
.conversation-container user-query,
.enable-extended-and-xl-grid .conversation-container user-query,
model-response-disclaimers,
.enable-extended-and-xl-grid .conversation-container model-response-disclaimers,
.zero-state-container,
.zero-state-block-container,
.chat-gems-deprecation-banner,
.turn-navigation-skeleton-inner {
  max-width: none !important;
}

.user-query-bubble-with-background:not(.edit-mode),
.user-query-container .submitted-quote-container {
  max-width: min(85%, 1400px) !important;
}

.enable-extended-and-xl-grid .response-container .response-container-header,
.enable-extended-and-xl-grid .response-container .response-container-footer,
.enable-extended-and-xl-grid .response-container-content .imported-chat-label,
.enable-extended-and-xl-grid .response-container-content > user-notice,
.enable-extended-and-xl-grid .response-container-content .bot-name,
.enable-extended-and-xl-grid .contextual-discovery-response-promotion,
.enable-extended-and-xl-grid .discovery-inline-banner,
.enable-extended-and-xl-grid .elicitation-waiting-message,
.enable-extended-and-xl-grid .feedback-form-turn-index,
.enable-extended-and-xl-grid .image-gen-shimmer-placeholder,
.enable-extended-and-xl-grid .model-response-label-announcer,
.enable-extended-and-xl-grid .return-to-dashboard-container,
.enable-extended-and-xl-grid .thoughts-container,
.enable-extended-and-xl-grid computer-use-pip,
.enable-extended-and-xl-grid personal-intelligence-banner,
.enable-extended-and-xl-grid remembered-items-response-block,
.enable-extended-and-xl-grid remy-goal-status-footer,
.enable-extended-and-xl-grid remy-processing-state,
.enable-extended-and-xl-grid remy-subagents-status-row,
.enable-extended-and-xl-grid response-language-toggle,
.enable-extended-and-xl-grid schedule-annotation,
.enable-extended-and-xl-grid schedule-annotation-v2,
.enable-extended-and-xl-grid spark-thinking-steps,
.enable-extended-and-xl-grid spark-waiting-for-user-banner,
.enable-extended-and-xl-grid thinking-overlay,
.enable-extended-and-xl-grid user-notice.above-response-notice,
message-content .markdown > *,
generated-image.luminous-layout {
  max-width: none !important;
}

input-container .input-area-container,
.lm-input-redesign .input-area-container,
.initial-input-area-container,
.initial-input-area.is-embedded,
input-container resque-banner,
input-container prompt-flow-bar,
input-container .in-conv-flow-bar,
input-container hallucination-disclaimer,
input-container condensed-tos-disclaimer,
.chat-container gxu-usage-warning-disclaimer.above-input-area,
.overlay-container[data-filedrop-id="chat-window-input-container"] {
  max-width: none !important;
}
`;

if (typeof CSSStyleSheet === 'function' && Array.isArray(document.adoptedStyleSheets)) {
  const sheet = new CSSStyleSheet();
  sheet.replaceSync(CSS);
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
  geminiUserscript.log('applied full-width chat via adoptedStyleSheets');
  return () => {
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter(s => s !== sheet);
  };
}

const style = document.createElement('style');
style.setAttribute('data-gemini-userscript', geminiUserscript.filename);
style.textContent = CSS;
(document.head || document.documentElement).appendChild(style);
geminiUserscript.log('applied full-width chat via <style>');
return () => {
  style.remove();
};
