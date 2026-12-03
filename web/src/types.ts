export interface ProfileSummary {
  id: string;
  name: string;
  family: string;
  os: string;
  mobile: boolean;
  description: string;
  user_agent: string;
  akamai_h2: string;
  client_hints: boolean;
}

export interface OrderedHeader {
  name: string;
  value: string;
}

export interface FormField {
  name: string;
  type: string;
  value: string;
  placeholder?: string;
  required?: boolean;
}

export interface FormInfo {
  index: number;
  id?: string;
  name?: string;
  action: string;
  method: string;
  enctype?: string;
  fields: FormField[];
}

export interface LinkInfo {
  index: number;
  text: string;
  url: string;
  rel?: string;
}

export interface SelectorMatch {
  index: number;
  tag: string;
  text: string;
  html: string;
  attributes?: Record<string, string>;
}

export interface CookieItem {
  name: string;
  value: string;
  domain: string;
  path: string;
  expires_unix: number;
  persistent: boolean;
  host_only: boolean;
  secure: boolean;
  http_only: boolean;
  same_site: number;
}

export interface Timings {
  dns_ms: number;
  tcp_ms: number;
  tls_ms: number;
  ttfb_ms: number;
  download_ms: number;
  total_ms: number;
}

export interface TabSnapshot {
  tab_id: string;
  persona_id: string;
  persona_name: string;
  akamai_h2: string;
  expected_ja4_prefix: string;
  method: string;
  requested_url: string;
  final_url: string;
  status_code: number;
  status: string;
  proto: string;
  remote_ip: string;
  tls_cipher?: string;
  tls_version?: string;
  reused_conn: boolean;
  content_type: string;
  content_encoding?: string;
  encoded_size: number;
  decoded_size: number;
  referrer_policy: string;
  timings: Timings;
  sent_pseudo_order: string[];
  sent_headers: OrderedHeader[];
  response_headers: OrderedHeader[];
  redirect_hops?: Array<{
    hop: number;
    method: string;
    url: string;
    status_code: number;
    location?: string;
    via: string;
    total_ms: number;
  }>;
  signals: {
    challenge_detected: boolean;
    provider?: string;
    signals?: string[];
  };
  dom: {
    title: string;
    description?: string;
    canonical_url?: string;
    open_graph?: Record<string, string>;
    json_ld?: string[];
    next_data?: string;
    hydration_snippets?: string[];
    discovered_endpoints?: string[];
    headings?: string[];
    links?: LinkInfo[];
    forms?: FormInfo[];
    scripts?: string[];
    stylesheets?: string[];
    markdown: string;
    text_content: string;
    sanitized_html: string;
  };
  body_text?: string;
  is_html: boolean;
  is_json: boolean;
  cookies: CookieItem[];
  can_back: boolean;
  can_forward: boolean;
  history_index: number;
  history: string[];
  har_entry_count: number;
  prewarmed_assets: number;
  curl_snippet: string;
}

export interface DiffRow {
  persona_id: string;
  persona_name: string;
  status_code: number;
  proto: string;
  tls_cipher?: string;
  final_url: string;
  title: string;
  decoded_size: number;
  total_ms: number;
  akamai_h2: string;
  signals: {
    challenge_detected: boolean;
    provider?: string;
    signals?: string[];
  };
  error?: string;
}
