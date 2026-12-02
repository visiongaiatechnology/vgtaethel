// STATUS: DIAMANT VGT SUPREME
// Public chat entry. The former 1853-line module is split into cohesive chat_* modules
// (repository 500-line rule). Every public export, DOM id/class, event name, API URL
// and error path is unchanged; importers keep using this entry.

export { scrollToBottom, addMessageToScreen, updateMessageBody, updateMessageWithThinking, appendFileChangesToMessage } from './chat_message.js';
export { formatMarkdown } from './chat_markdown.js';
export { showToolRequest, rejectTool, executeApprovedTool, openHandoffModal } from './chat_tools.js';
export { sendMessage } from './chat_send.js';
export { triggerNextInference } from './chat_run.js';
export { loadSessionsList, loadSession, startNewSession, deleteSession, loadChatHistory, saveChatHistory } from './chat_sessions.js';
export { addAgentLog, updateChecklistUI } from './chat_checklist.js';
