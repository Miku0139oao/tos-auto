export interface Meta {
  allow_anonymous: boolean;
  allow_anonymous_playground: boolean;
  logged_in: boolean;
  login_required: boolean;
  login_url: string;
  max_message_chars: number;
  display_name?: string;
  auth_error?: string;
}

export interface ToolInfo {
  name: string;
  description: string;
  read_only: boolean;
  parameters: unknown;
}

export interface GeneratedCard {
  mime: string;
  name: string;
  src: string;
}

export interface AskImage {
  media_type: 'image/jpeg' | 'image/png';
  data: string;
}

export interface Attachment {
  id: number;
  name: string;
  mediaType: 'image/jpeg' | 'image/png';
  size: number;
  data: string;
  preview: string;
}

/** 隱私安全的進度標籤：只存狀態文字與時間，不含思維或工具參數。 */
export interface ChatProgressStep {
  text: string;
  /** Client-side timestamp in ms. */
  at: number;
}

export interface ChatMessage {
  id: number;
  role: 'user' | 'assistant';
  text: string;
  error?: string;
  stopped?: boolean;
  images?: string[];
  /** 伺服器工具產生的圖卡（image 事件；data URL，可直接顯示與下載）。 */
  cards?: GeneratedCard[];
  /** Progress label from the server (status events) shown while the turn runs. */
  status?: string;
  /** Intermediate delta stream preserved when done.reply supersedes it. */
  streamTrace?: string;
  /** 串流中斷後，已從伺服器歷史取回完整回覆。 */
  recovered?: boolean;
  /** Client timestamp when this turn started (ms). */
  startedAt?: number;
  /** Privacy-safe progress timeline (labels only) shown while the turn runs. */
  progress?: ChatProgressStep[];
  /** Original prompt text for one-click retry on error or aborted turns. */
  prompt?: string;
  /** Original outgoing images for retry when a request with attachments fails. */
  retryImages?: AskImage[];
  /** 伺服器回傳的錯誤代碼（例如 busy），用於區分可否安全重試。 */
  errorCode?: string;
  /** 合併歷史時緊接在前的歷史助理訊息 id；done 後若文字相同就移除它。 */
  historyDuplicateId?: number;
}

export interface AskDone {
  reply: string;
  conversation_id: string;
  requests_left_today: number | null;
  logged_in: boolean;
  /** 伺服器持有回合的 id（可續傳串流）；舊版伺服器沒有這個欄位。 */
  turn_id?: string;
}

export interface AskError {
  code: string;
  message: string;
  retry_after?: number;
}

export interface StarterPrompt {
  category: string;
  text: string;
}

export interface ConversationSummary {
  id: string;
  title: string;
  created_at: string;
  updated_at: string;
  archived_at?: string;
}

export interface ConversationDetailMessage {
  role: string;
  content: string;
  created_at?: string;
}

export interface ConversationDetail extends ConversationSummary {
  messages: ConversationDetailMessage[];
}
