import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Activity,
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  Check,
  Code2,
  Cookie,
  Copy,
  Download,
  Eye,
  FileText,
  GitCompare,
  Globe,
  Layers,
  Lock,
  Plus,
  RotateCw,
  Search,
  Send,
  Shield,
  Sparkles,
  Terminal,
  Trash2,
  X,
} from "lucide-react";
import type { DiffRow, ProfileSummary, SelectorMatch, TabSnapshot } from "./types";

interface ClientTab {
  id: string;
  persona: string;
  label: string;
  urlInput: string;
  snapshot: TabSnapshot | null;
}

type ViewTab = "preview" | "forms" | "markdown" | "dom" | "wire" | "cookies" | "raw";

const SAME_SITE_LABELS = ["Default", "Lax", "Strict", "None"];

function fmtBytes(b: number): string {
  if (b < 1024) return `${b} B`;
  if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
  return `${(b / (1024 * 1024)).toFixed(2)} MB`;
}

export function App() {
  const [mode, setMode] = useState<"public" | "personal">("personal");
  const [profiles, setProfiles] = useState<ProfileSummary[]>([]);
  const [tabs, setTabs] = useState<ClientTab[]>([]);
  const [activeTabId, setActiveTabId] = useState<string>("");
  const [view, setView] = useState<ViewTab>("preview");
  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [prewarm, setPrewarm] = useState(false);
  const [metaRefresh, setMetaRefresh] = useState(true);
  const [linkFilter, setLinkFilter] = useState("");
  const [formValues, setFormValues] = useState<Record<string, string>>({});
  const [selectorInput, setSelectorInput] = useState("h1, h2, a");
  const [selectorResults, setSelectorResults] = useState<SelectorMatch[]>([]);
  const [diffRows, setDiffRows] = useState<DiffRow[] | null>(null);
  const [parityData, setParityData] = useState<Record<string, unknown> | null>(null);
  const [copiedKey, setCopiedKey] = useState("");

  const activeTab = useMemo(() => tabs.find((t) => t.id === activeTabId) || null, [tabs, activeTabId]);
  const snap = activeTab?.snapshot || null;

  const copyText = (key: string, txt: string) => {
    void navigator.clipboard.writeText(txt);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(""), 1600);
  };

  const createServerTab = useCallback(async (persona = "chrome_155_win", initialURL = "https://tls.peet.ws/api/all") => {
    const res = await fetch("/api/v1/tabs", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ persona }),
    });
    const data = await res.json();
    if (!res.ok || !data.tab_id) {
      setErrorMsg(data.error || "Failed to initialize virtual tab");
      return;
    }
    const tab: ClientTab = {
      id: data.tab_id,
      persona: data.persona,
      label: "New Virtual Tab",
      urlInput: initialURL,
      snapshot: null,
    };
    setTabs((prev) => [...prev, tab]);
    setActiveTabId(data.tab_id);
  }, []);

  useEffect(() => {
    void (async () => {
      try {
        const [hRes, pRes] = await Promise.all([fetch("/healthz"), fetch("/api/v1/profiles")]);
        if (hRes.ok) {
          const h = await hRes.json();
          if (h.mode === "public" || h.mode === "personal") setMode(h.mode);
        }
        if (pRes.ok) {
          const p = await pRes.json();
          setProfiles(p.profiles || []);
        }
      } catch {}
      await createServerTab("chrome_155_win", "https://tls.peet.ws/api/all");
    })();
  }, [createServerTab]);

  const applySnapshot = (tabId: string, nextSnap: TabSnapshot) => {
    setDiffRows(null);
    setParityData(null);
    setSelectorResults([]);
    setTabs((prev) =>
      prev.map((t) =>
        t.id === tabId
          ? {
              ...t,
              persona: nextSnap.persona_id,
              urlInput: nextSnap.final_url,
              label: nextSnap.dom?.title?.trim() || new URL(nextSnap.final_url).hostname,
              snapshot: nextSnap,
            }
          : t
      )
    );
    const nextForms: Record<string, string> = {};
    for (const f of nextSnap.dom?.forms || []) {
      for (const fld of f.fields || []) {
        nextForms[`${f.index}:${fld.name}`] = fld.value || "";
      }
    }
    setFormValues(nextForms);
  };

  const runTabAction = async (endpoint: string, body?: unknown) => {
    if (!activeTab) return;
    setLoading(true);
    setErrorMsg("");
    try {
      const res = await fetch(`/api/v1/tabs/${encodeURIComponent(activeTab.id)}/${endpoint}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: body ? JSON.stringify(body) : "{}",
      });
      const data = await res.json();
      if (!res.ok) {
        setErrorMsg(data.error || `HTTP ${res.status}`);
        return;
      }
      applySnapshot(activeTab.id, data as TabSnapshot);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : "Network error");
    } finally {
      setLoading(false);
    }
  };

  const handleNavigate = (e?: React.FormEvent, explicitURL?: string) => {
    e?.preventDefault();
    if (!activeTab) return;
    let raw = (explicitURL ?? activeTab.urlInput).trim();
    if (!raw) return;
    if (!/^https?:\/\//i.test(raw)) {
      if (raw.startsWith("/")) {
        raw = window.location.origin + raw;
      } else {
        raw = "https://" + raw;
      }
    }
    void runTabAction("navigate", {
      url: raw,
      follow_meta_refresh: metaRefresh,
      prewarm_assets: prewarm,
    });
  };

  const handlePersonaChange = async (persona: string) => {
    if (!activeTab) return;
    const res = await fetch(`/api/v1/tabs/${encodeURIComponent(activeTab.id)}/persona`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ persona }),
    });
    if (res.ok) {
      setTabs((prev) => prev.map((t) => (t.id === activeTab.id ? { ...t, persona } : t)));
    }
  };

  const handleCloseTab = async (id: string) => {
    void fetch(`/api/v1/tabs/${encodeURIComponent(id)}`, { method: "DELETE" });
    setTabs((prev) => {
      const filtered = prev.filter((t) => t.id !== id);
      if (activeTabId === id && filtered.length > 0) {
        setActiveTabId(filtered[filtered.length - 1].id);
      }
      return filtered;
    });
  };

  const handleRunDiff = async () => {
    if (!activeTab) return;
    let raw = activeTab.urlInput.trim();
    if (!/^https?:\/\//i.test(raw)) raw = "https://" + raw;
    setLoading(true);
    setErrorMsg("");
    try {
      const res = await fetch("/api/v1/diff", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ url: raw }),
      });
      const data = await res.json();
      if (!res.ok) {
        setErrorMsg(data.error || "Diff failed");
      } else {
        setDiffRows(data.results || []);
      }
    } finally {
      setLoading(false);
    }
  };

  const handleRunParity = async () => {
    if (!activeTab) return;
    setLoading(true);
    setErrorMsg("");
    try {
      const res = await fetch("/api/v1/parity", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ persona: activeTab.persona }),
      });
      const data = await res.json();
      if (!res.ok) {
        setErrorMsg(data.error || "Parity check failed");
      } else {
        setParityData(data);
      }
    } finally {
      setLoading(false);
    }
  };

  const handleSelectorQuery = async () => {
    if (!activeTab || !selectorInput.trim()) return;
    const res = await fetch(`/api/v1/tabs/${encodeURIComponent(activeTab.id)}/selector`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ selector: selectorInput.trim() }),
    });
    const data = await res.json();
    if (res.ok) setSelectorResults(data.matches || []);
  };

  const filteredLinks = useMemo(() => {
    const list = snap?.dom?.links || [];
    const q = linkFilter.trim().toLowerCase();
    if (!q) return list;
    return list.filter((l) => l.text.toLowerCase().includes(q) || l.url.toLowerCase().includes(q));
  }, [snap, linkFilter]);

  return (
    <div className="flex min-h-screen flex-col bg-zinc-950 text-zinc-100">
      {/* Top Virtual Browser Tab Strip */}
      <header className="border-b border-white/8 bg-zinc-900/75 backdrop-blur-md">
        <div className="flex items-center justify-between gap-2 px-3 pt-2">
          <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto pb-1.5">
            <div className="mr-2 flex shrink-0 items-center gap-2 rounded-lg bg-emerald-500/12 px-2.5 py-1 text-xs font-semibold text-emerald-300 ring-1 ring-emerald-500/25">
              <Globe className="h-3.5 w-3.5" />
              <span>Mirage</span>
            </div>
            {tabs.map((t) => {
              const active = t.id === activeTabId;
              return (
                <div
                  key={t.id}
                  onClick={() => setActiveTabId(t.id)}
                  className={`group flex max-w-[210px] shrink-0 cursor-pointer items-center gap-2 rounded-t-lg border px-3 py-1.5 text-xs transition ${
                    active
                      ? "border-white/15 bg-zinc-950 text-white"
                      : "border-transparent bg-zinc-900/60 text-zinc-400 hover:bg-zinc-800/70 hover:text-zinc-200"
                  }`}
                >
                  <span
                    className={`h-2 w-2 shrink-0 rounded-full ${
                      t.snapshot
                        ? t.snapshot.status_code < 400
                          ? "bg-emerald-400"
                          : "bg-amber-400"
                        : "bg-zinc-600"
                    }`}
                  />
                  <span className="truncate font-medium">{t.label}</span>
                  {tabs.length > 1 && (
                    <button
                      type="button"
                      onClick={(ev) => {
                        ev.stopPropagation();
                        void handleCloseTab(t.id);
                      }}
                      className="rounded p-0.5 text-zinc-500 opacity-60 hover:bg-white/10 hover:text-white group-hover:opacity-100"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  )}
                </div>
              );
            })}
            <button
              type="button"
              onClick={() => void createServerTab(activeTab?.persona || "chrome_155_win", "https://httpbin.org/headers")}
              title="New Virtual Browser Tab"
              className="ml-1 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-white/10 bg-white/[0.04] text-zinc-300 hover:bg-white/10"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>

          <div className="flex shrink-0 items-center gap-2 pb-1.5 text-[11px]">
            <span
              className={`inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 font-medium ${
                mode === "public"
                  ? "bg-sky-500/15 text-sky-300 ring-1 ring-sky-500/25"
                  : "bg-emerald-500/15 text-emerald-300 ring-1 ring-emerald-500/25"
              }`}
            >
              <Shield className="h-3 w-3" />
              {mode === "public" ? "Public SSRF Shield" : "Personal Full Mode"}
            </span>
          </div>
        </div>

        {/* Omnibox / Browser Navigation Bar */}
        {activeTab && (
          <div className="flex flex-wrap items-center gap-2 border-t border-white/6 bg-zinc-950/90 px-3 py-2">
            <div className="flex items-center gap-1">
              <button
                type="button"
                disabled={!snap?.can_back || loading}
                onClick={() => void runTabAction("back")}
                className="rounded-lg border border-white/10 bg-white/[0.03] p-1.5 text-zinc-300 hover:bg-white/10 disabled:opacity-35"
                title="Back"
              >
                <ArrowLeft className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                disabled={!snap?.can_forward || loading}
                onClick={() => void runTabAction("forward")}
                className="rounded-lg border border-white/10 bg-white/[0.03] p-1.5 text-zinc-300 hover:bg-white/10 disabled:opacity-35"
                title="Forward"
              >
                <ArrowRight className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                disabled={!snap || loading}
                onClick={() => void runTabAction("reload")}
                className="rounded-lg border border-white/10 bg-white/[0.03] p-1.5 text-zinc-300 hover:bg-white/10 disabled:opacity-35"
                title="Reload"
              >
                <RotateCw className={`h-3.5 w-3.5 ${loading ? "animate-spin text-emerald-400" : ""}`} />
              </button>
            </div>

            <form onSubmit={(e) => handleNavigate(e)} className="flex min-w-[260px] flex-1 items-center gap-2">
              <div className="flex flex-1 items-center gap-2 rounded-xl border border-white/12 bg-zinc-900/90 px-3 py-1.5 focus-within:border-emerald-500/50">
                <Lock className="h-3.5 w-3.5 shrink-0 text-emerald-400" />
                <input
                  value={activeTab.urlInput}
                  onChange={(e) =>
                    setTabs((prev) =>
                      prev.map((t) => (t.id === activeTab.id ? { ...t, urlInput: e.target.value } : t))
                    )
                  }
                  placeholder="https://example.com"
                  className="mono w-full bg-transparent text-xs text-white outline-none placeholder:text-zinc-500"
                />
                {snap && (
                  <span className="mono shrink-0 rounded bg-white/[0.06] px-1.5 py-0.5 text-[10px] text-zinc-300">
                    {snap.status_code} · {snap.proto} · {snap.timings.total_ms.toFixed(0)}ms
                  </span>
                )}
              </div>
              <button
                type="submit"
                disabled={loading}
                className="inline-flex shrink-0 items-center gap-1.5 rounded-xl bg-emerald-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 transition hover:bg-emerald-400 disabled:opacity-50"
              >
                <Send className="h-3.5 w-3.5" />
                {loading ? "Loading..." : "Go"}
              </button>
            </form>

            <div className="flex flex-wrap items-center gap-2">
              <select
                value={activeTab.persona}
                onChange={(e) => void handlePersonaChange(e.target.value)}
                className="rounded-xl border border-white/12 bg-zinc-900 px-2.5 py-1.5 text-xs text-zinc-200 outline-none focus:border-emerald-500/50"
              >
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>

              <button
                type="button"
                onClick={() => void handleRunDiff()}
                disabled={loading}
                className="inline-flex items-center gap-1 rounded-xl border border-white/12 bg-white/[0.04] px-2.5 py-1.5 text-xs text-zinc-200 hover:bg-white/10"
                title="Compare across Chrome, Firefox, Safari, Android"
              >
                <GitCompare className="h-3.5 w-3.5 text-sky-400" />
                Diff Browsers
              </button>

              <button
                type="button"
                onClick={() => void handleRunParity()}
                disabled={loading}
                className="inline-flex items-center gap-1 rounded-xl border border-white/12 bg-white/[0.04] px-2.5 py-1.5 text-xs text-zinc-200 hover:bg-white/10"
                title="Verify live TLS JA4 & Akamai H2 wire fingerprint"
              >
                <Sparkles className="h-3.5 w-3.5 text-emerald-400" />
                Wire Parity
              </button>
            </div>
          </div>
        )}

        {/* Quick Presets & Navigation Toggles */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-white/6 bg-zinc-950/60 px-3 py-1.5 text-[11px] text-zinc-400">
          <div className="flex flex-wrap items-center gap-1.5">
            <span>Quick Probes:</span>
            {[
              ["TLS/H2 Lab", "https://tls.peet.ws/api/all"],
              ["HTTP Headers", "https://httpbin.org/headers"],
              ["Hacker News", "https://news.ycombinator.com"],
              ["Example", "https://example.com"],
            ].map(([lbl, u]) => (
              <button
                key={lbl}
                type="button"
                onClick={() => handleNavigate(undefined, u)}
                className="rounded-md border border-white/8 bg-white/[0.03] px-2 py-0.5 text-zinc-300 hover:border-emerald-500/40 hover:text-white"
              >
                {lbl}
              </button>
            ))}
          </div>
          <div className="flex items-center gap-3">
            <label className="flex cursor-pointer items-center gap-1.5">
              <input type="checkbox" checked={metaRefresh} onChange={(e) => setMetaRefresh(e.target.checked)} />
              <span>Meta Refresh</span>
            </label>
            <label className="flex cursor-pointer items-center gap-1.5">
              <input type="checkbox" checked={prewarm} onChange={(e) => setPrewarm(e.target.checked)} />
              <span>Prewarm CSS</span>
            </label>
          </div>
        </div>
      </header>

      {/* Main Content */}
      <main className="mx-auto flex w-full max-w-7xl flex-1 flex-col gap-4 p-4">
        {errorMsg && (
          <div className="flex items-center gap-2 rounded-xl border border-rose-500/30 bg-rose-500/10 px-4 py-2.5 text-xs text-rose-200">
            <AlertTriangle className="h-4 w-4 shrink-0" />
            <span>{errorMsg}</span>
          </div>
        )}

        {/* Multi-Browser Diff Panel */}
        {diffRows && (
          <div className="rounded-2xl border border-white/10 bg-zinc-900/70 p-4">
            <div className="mb-3 flex items-center justify-between">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-white">
                <GitCompare className="h-4 w-4 text-sky-400" />
                Cross-Browser Wire Comparison
              </h2>
              <button type="button" onClick={() => setDiffRows(null)} className="text-xs text-zinc-400 hover:text-white">
                Close
              </button>
            </div>
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead className="border-b border-white/10 text-zinc-400">
                  <tr>
                    <th className="py-2 pr-4">Persona</th>
                    <th className="py-2 pr-4">Status</th>
                    <th className="py-2 pr-4">Proto / Cipher</th>
                    <th className="py-2 pr-4">Size / Time</th>
                    <th className="py-2 pr-4">Akamai HTTP/2</th>
                    <th className="py-2">Page Title / Signal</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-white/6">
                  {diffRows.map((row) => (
                    <tr key={row.persona_id}>
                      <td className="py-2.5 pr-4 font-medium text-white">{row.persona_name}</td>
                      <td className="mono py-2.5 pr-4">
                        {row.error ? <span className="text-rose-400">ERR</span> : <span className="text-emerald-300">{row.status_code}</span>}
                      </td>
                      <td className="mono py-2.5 pr-4 text-zinc-300">{row.proto} · {row.tls_cipher || "-"}</td>
                      <td className="mono py-2.5 pr-4 text-zinc-300">{fmtBytes(row.decoded_size)} · {row.total_ms.toFixed(0)}ms</td>
                      <td className="mono py-2.5 pr-4 text-[11px] text-sky-300">{row.akamai_h2}</td>
                      <td className="py-2.5 text-zinc-300">
                        {row.error || row.title || "(no title)"}
                        {row.signals?.challenge_detected && (
                          <span className="ml-2 rounded bg-amber-500/20 px-1.5 py-0.5 text-[10px] text-amber-300">
                            {row.signals.provider}
                          </span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}

        {/* Wire Parity Lab Panel */}
        {parityData && (
          <div className="rounded-2xl border border-emerald-500/25 bg-emerald-950/20 p-4">
            <div className="mb-2 flex items-center justify-between">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-emerald-300">
                <Sparkles className="h-4 w-4" />
                Live TLS &amp; HTTP/2 Parity Verification ({String(parityData.persona || "")})
              </h2>
              <button type="button" onClick={() => setParityData(null)} className="text-xs text-zinc-400 hover:text-white">
                Close
              </button>
            </div>
            <pre className="mono max-h-72 overflow-auto rounded-xl border border-white/10 bg-zinc-950 p-3 text-[11px] text-zinc-200">
              {JSON.stringify(parityData, null, 2)}
            </pre>
          </div>
        )}

        {/* Empty State */}
        {!snap && !loading && (
          <div className="flex flex-1 flex-col items-center justify-center rounded-2xl border border-dashed border-white/12 bg-zinc-900/35 p-10 text-center">
            <Globe className="mb-3 h-10 w-10 text-emerald-400" />
            <h1 className="text-lg font-semibold text-white">Zero-Browser HTTP Emulator Ready</h1>
            <p className="mt-1 max-w-xl text-xs text-zinc-400">
              Replicates real Chrome, Firefox, and Safari TLS ClientHello (JA4), HTTP/2 Akamai frames, ordered headers,
              RFC 6265 cookies, HTML forms, and SPA hydration JSON without launching any browser process.
            </p>
            <div className="mt-5 flex flex-wrap justify-center gap-2">
              <button
                type="button"
                onClick={() => handleNavigate(undefined, "https://tls.peet.ws/api/all")}
                className="rounded-xl bg-emerald-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400"
              >
                Inspect Live TLS &amp; H2 Fingerprint
              </button>
              <button
                type="button"
                onClick={() => handleNavigate(undefined, "https://news.ycombinator.com")}
                className="rounded-xl border border-white/15 bg-white/[0.04] px-4 py-2 text-xs font-medium text-white hover:bg-white/10"
              >
                Browse Hacker News in Fake Chrome
              </button>
            </div>
          </div>
        )}

        {/* Active Virtual Tab Output */}
        {snap && (
          <>
            {/* Status Telemetry Strip */}
            <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-5">
              <div className="rounded-xl border border-white/10 bg-zinc-900/60 p-3">
                <div className="mono text-[10px] uppercase text-zinc-500">Protocol &amp; TLS</div>
                <div className="mono mt-1 truncate text-xs font-semibold text-white">
                  {snap.proto} · {snap.tls_version || "Plain"}
                </div>
                <div className="mono truncate text-[10px] text-zinc-400">{snap.tls_cipher || snap.remote_ip}</div>
              </div>
              <div className="rounded-xl border border-white/10 bg-zinc-900/60 p-3">
                <div className="mono text-[10px] uppercase text-zinc-500">Timing Waterfall</div>
                <div className="mono mt-1 text-xs font-semibold text-emerald-300">{snap.timings.total_ms.toFixed(1)} ms</div>
                <div className="mono truncate text-[10px] text-zinc-400">
                  TLS {snap.timings.tls_ms.toFixed(0)}ms · TTFB {snap.timings.ttfb_ms.toFixed(0)}ms
                </div>
              </div>
              <div className="rounded-xl border border-white/10 bg-zinc-900/60 p-3">
                <div className="mono text-[10px] uppercase text-zinc-500">Payload &amp; Encoding</div>
                <div className="mono mt-1 text-xs font-semibold text-white">{fmtBytes(snap.decoded_size)}</div>
                <div className="mono truncate text-[10px] text-zinc-400">
                  wire {fmtBytes(snap.encoded_size)} ({snap.content_encoding || "raw"})
                </div>
              </div>
              <div className="rounded-xl border border-white/10 bg-zinc-900/60 p-3">
                <div className="mono text-[10px] uppercase text-zinc-500">Extracted DOM</div>
                <div className="mono mt-1 text-xs font-semibold text-white">
                  {snap.dom?.links?.length || 0} links · {snap.dom?.forms?.length || 0} forms
                </div>
                <div className="mono truncate text-[10px] text-zinc-400">{snap.cookies?.length || 0} cookies active</div>
              </div>
              <div className="rounded-xl border border-white/10 bg-zinc-900/60 p-3">
                <div className="mono text-[10px] uppercase text-zinc-500">Akamai H2 Signature</div>
                <div className="mono mt-1 truncate text-[11px] font-semibold text-sky-300">{snap.akamai_h2}</div>
                <div className="mono truncate text-[10px] text-zinc-400">{snap.persona_id}</div>
              </div>
            </div>

            {snap.signals?.challenge_detected && (
              <div className="flex items-center gap-2 rounded-xl border border-amber-500/35 bg-amber-500/10 px-4 py-2 text-xs text-amber-200">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>
                  Bot/Verification gate observed ({snap.signals.provider}): {(snap.signals.signals || []).join(" · ")}
                </span>
              </div>
            )}

            {/* Inspector Sub-Tabs */}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap gap-1.5">
                {(
                  [
                    ["preview", "Safe Render", Eye],
                    ["forms", `Forms & Links (${(snap.dom?.forms?.length || 0) + (snap.dom?.links?.length || 0)})`, Layers],
                    ["markdown", "Markdown", FileText],
                    ["dom", "DOM & Selectors", Search],
                    ["wire", "Wire & HAR", Activity],
                    ["cookies", `Cookies (${snap.cookies?.length || 0})`, Cookie],
                    ["raw", "Raw Source", Code2],
                  ] as const
                ).map(([id, label, Icon]) => (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setView(id)}
                    className={`inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium transition ${
                      view === id
                        ? "bg-white text-zinc-950"
                        : "border border-white/10 bg-white/[0.04] text-zinc-300 hover:bg-white/10"
                    }`}
                  >
                    <Icon className="h-3.5 w-3.5" />
                    {label}
                  </button>
                ))}
              </div>

              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => copyText("curl", snap.curl_snippet)}
                  className="inline-flex items-center gap-1 rounded-xl border border-white/12 bg-white/[0.04] px-2.5 py-1.5 text-xs text-zinc-200 hover:bg-white/10"
                >
                  {copiedKey === "curl" ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Terminal className="h-3.5 w-3.5" />}
                  Copy curl
                </button>
                <a
                  href={`/api/v1/tabs/${encodeURIComponent(activeTab!.id)}/har`}
                  className="inline-flex items-center gap-1 rounded-xl border border-white/12 bg-white/[0.04] px-2.5 py-1.5 text-xs text-zinc-200 hover:bg-white/10"
                >
                  <Download className="h-3.5 w-3.5" />
                  Export HAR ({snap.har_entry_count})
                </a>
              </div>
            </div>

            {/* Viewport Views */}
            <div className="rounded-2xl border border-white/10 bg-zinc-900/60 p-4">
              {view === "preview" && (
                <div className="space-y-3">
                  {snap.redirect_hops && snap.redirect_hops.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                      <span className="text-zinc-400">Redirects:</span>
                      {snap.redirect_hops.map((h) => (
                        <span key={h.hop} className="mono rounded bg-white/[0.05] px-2 py-0.5 text-zinc-300">
                          {h.status_code} ({h.via}) → {h.location}
                        </span>
                      ))}
                    </div>
                  )}
                  {snap.is_html && snap.dom?.sanitized_html ? (
                    <iframe
                      title="Mirage Safe Static Preview"
                      sandbox=""
                      srcDoc={snap.dom.sanitized_html}
                      className="h-[560px] w-full rounded-xl border border-white/10 bg-white"
                    />
                  ) : (
                    <pre className="mono max-h-[560px] overflow-auto rounded-xl border border-white/10 bg-zinc-950 p-4 text-xs text-zinc-200">
                      {snap.body_text || "(binary or empty body)"}
                    </pre>
                  )}
                </div>
              )}

              {view === "forms" && (
                <div className="grid gap-4 lg:grid-cols-2">
                  <div className="space-y-3">
                    <h3 className="text-sm font-semibold text-white">Parsed Forms (Auto CSRF Preservation)</h3>
                    {(snap.dom?.forms || []).length === 0 && <p className="text-xs text-zinc-400">No HTML forms on this page.</p>}
                    {(snap.dom?.forms || []).map((f) => (
                      <form
                        key={f.index}
                        onSubmit={(e) => {
                          e.preventDefault();
                          const fields: Record<string, string> = {};
                          for (const fld of f.fields || []) {
                            fields[fld.name] = formValues[`${f.index}:${fld.name}`] ?? fld.value ?? "";
                          }
                          void runTabAction("form", { form_index: f.index, fields });
                        }}
                        className="space-y-2.5 rounded-xl border border-white/10 bg-zinc-950/70 p-3.5 text-xs"
                      >
                        <div className="mono flex items-center justify-between text-[11px] text-emerald-300">
                          <span>
                            Form #{f.index} · {f.method}
                          </span>
                          <span className="truncate text-zinc-400">{f.action}</span>
                        </div>
                        {(f.fields || []).map((fld) => (
                          <div key={fld.name} className="space-y-1">
                            <label className="mono flex items-center justify-between text-[11px] text-zinc-400">
                              <span>{fld.name}</span>
                              <span className="text-zinc-500">{fld.type}</span>
                            </label>
                            <input
                              value={formValues[`${f.index}:${fld.name}`] ?? fld.value ?? ""}
                              onChange={(e) =>
                                setFormValues((prev) => ({ ...prev, [`${f.index}:${fld.name}`]: e.target.value }))
                              }
                              className="mono w-full rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 text-white outline-none focus:border-emerald-500/50"
                            />
                          </div>
                        ))}
                        <button
                          type="submit"
                          disabled={loading}
                          className="rounded-lg bg-emerald-500 px-3 py-1.5 font-semibold text-zinc-950 hover:bg-emerald-400"
                        >
                          Submit Form Inside Virtual Tab
                        </button>
                      </form>
                    ))}
                  </div>

                  <div className="space-y-3">
                    <div className="flex items-center justify-between gap-2">
                      <h3 className="text-sm font-semibold text-white">Clickable Links</h3>
                      <input
                        value={linkFilter}
                        onChange={(e) => setLinkFilter(e.target.value)}
                        placeholder="Filter links..."
                        className="rounded-lg border border-white/10 bg-zinc-950 px-2.5 py-1 text-xs text-white outline-none"
                      />
                    </div>
                    <div className="max-h-[480px] space-y-1.5 overflow-auto pr-1">
                      {filteredLinks.slice(0, 80).map((l) => (
                        <div
                          key={l.index}
                          className="flex items-center justify-between gap-2 rounded-lg border border-white/8 bg-zinc-950/70 px-3 py-2 text-xs"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="truncate font-medium text-white">{l.text || "(no anchor text)"}</div>
                            <div className="mono truncate text-[11px] text-zinc-400">{l.url}</div>
                          </div>
                          <button
                            type="button"
                            onClick={() => void runTabAction("click", { link_index: l.index })}
                            className="shrink-0 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-1 text-[11px] font-medium text-emerald-300 hover:bg-emerald-500/20"
                          >
                            Click
                          </button>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              )}

              {view === "markdown" && (
                <div className="space-y-2">
                  <div className="flex justify-end">
                    <button
                      type="button"
                      onClick={() => copyText("md", snap.dom?.markdown || snap.body_text || "")}
                      className="inline-flex items-center gap-1 rounded-lg border border-white/12 bg-white/[0.04] px-2.5 py-1 text-xs text-zinc-200 hover:bg-white/10"
                    >
                      {copiedKey === "md" ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
                      Copy Markdown
                    </button>
                  </div>
                  <pre className="mono max-h-[540px] overflow-auto whitespace-pre-wrap rounded-xl border border-white/10 bg-zinc-950 p-4 text-xs leading-relaxed text-zinc-200">
                    {snap.dom?.markdown || snap.body_text || "(empty)"}
                  </pre>
                </div>
              )}

              {view === "dom" && (
                <div className="space-y-4 text-xs">
                  <div className="flex flex-wrap gap-2">
                    <input
                      value={selectorInput}
                      onChange={(e) => setSelectorInput(e.target.value)}
                      placeholder="CSS selector e.g. article h2, meta, .price"
                      className="mono flex-1 rounded-xl border border-white/12 bg-zinc-950 px-3 py-2 text-white outline-none focus:border-emerald-500/50"
                    />
                    <button
                      type="button"
                      onClick={() => void handleSelectorQuery()}
                      className="rounded-xl bg-white px-4 py-2 font-semibold text-zinc-950 hover:bg-zinc-200"
                    >
                      Run CSS Query
                    </button>
                  </div>
                  {selectorResults.length > 0 && (
                    <div className="max-h-60 space-y-1.5 overflow-auto rounded-xl border border-white/10 bg-zinc-950 p-3">
                      {selectorResults.map((m) => (
                        <div key={m.index} className="border-b border-white/6 pb-1.5 last:border-0">
                          <span className="mono text-emerald-400">&lt;{m.tag}&gt;</span>{" "}
                          <span className="text-zinc-200">{m.text}</span>
                        </div>
                      ))}
                    </div>
                  )}

                  <div className="grid gap-3 lg:grid-cols-2">
                    <div className="rounded-xl border border-white/10 bg-zinc-950 p-3">
                      <h4 className="mb-2 font-semibold text-white">Hydration &amp; JSON-LD</h4>
                      <pre className="mono max-h-60 overflow-auto text-[11px] text-sky-200">
                        {JSON.stringify(
                          {
                            next_data: snap.dom?.next_data ? "(present)" : "",
                            json_ld: snap.dom?.json_ld || [],
                            open_graph: snap.dom?.open_graph || {},
                            hydration_snippets: snap.dom?.hydration_snippets || [],
                          },
                          null,
                          2
                        )}
                      </pre>
                    </div>
                    <div className="rounded-xl border border-white/10 bg-zinc-950 p-3">
                      <h4 className="mb-2 font-semibold text-white">Discovered API Endpoints &amp; Assets</h4>
                      <pre className="mono max-h-60 overflow-auto text-[11px] text-zinc-300">
                        {JSON.stringify(
                          {
                            endpoints: snap.dom?.discovered_endpoints || [],
                            stylesheets: snap.dom?.stylesheets || [],
                            scripts: snap.dom?.scripts || [],
                          },
                          null,
                          2
                        )}
                      </pre>
                    </div>
                  </div>
                </div>
              )}

              {view === "wire" && (
                <div className="grid gap-4 lg:grid-cols-2 text-xs">
                  <div className="rounded-xl border border-white/10 bg-zinc-950 p-3.5">
                    <h3 className="mb-2 font-semibold text-emerald-300">Sent Wire Pseudo-Headers &amp; Ordered Headers</h3>
                    <div className="mono mb-2 text-[11px] text-sky-300">
                      Pseudo Order: {(snap.sent_pseudo_order || []).join(" → ")}
                    </div>
                    <div className="mono max-h-80 space-y-1 overflow-auto text-[11px]">
                      {(snap.sent_headers || []).map((h, i) => (
                        <div key={`${h.name}-${i}`} className="flex gap-2">
                          <span className="shrink-0 text-zinc-400">{i + 1}.</span>
                          <span className="shrink-0 text-emerald-300">{h.name}:</span>
                          <span className="break-all text-zinc-200">{h.value}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                  <div className="rounded-xl border border-white/10 bg-zinc-950 p-3.5">
                    <h3 className="mb-2 font-semibold text-white">Response Headers &amp; Timings</h3>
                    <div className="mono mb-2 grid grid-cols-5 gap-1 rounded bg-white/[0.04] p-2 text-[10px] text-zinc-300">
                      <span>DNS {snap.timings.dns_ms.toFixed(1)}ms</span>
                      <span>TCP {snap.timings.tcp_ms.toFixed(1)}ms</span>
                      <span>TLS {snap.timings.tls_ms.toFixed(1)}ms</span>
                      <span>TTFB {snap.timings.ttfb_ms.toFixed(1)}ms</span>
                      <span>DL {snap.timings.download_ms.toFixed(1)}ms</span>
                    </div>
                    <div className="mono max-h-72 space-y-1 overflow-auto text-[11px]">
                      {(snap.response_headers || []).map((h, i) => (
                        <div key={`${h.name}-${i}`} className="flex gap-2">
                          <span className="shrink-0 text-sky-300">{h.name}:</span>
                          <span className="break-all text-zinc-200">{h.value}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              )}

              {view === "cookies" && (
                <div className="space-y-3 text-xs">
                  <div className="flex items-center justify-between">
                    <h3 className="font-semibold text-white">Active Cookie Jar (RFC 6265 + PublicSuffix)</h3>
                    <button
                      type="button"
                      onClick={async () => {
                        await fetch(`/api/v1/tabs/${encodeURIComponent(activeTab!.id)}/cookies`, { method: "DELETE" });
                        setTabs((prev) =>
                          prev.map((t) =>
                            t.id === activeTab!.id && t.snapshot
                              ? { ...t, snapshot: { ...t.snapshot, cookies: [] } }
                              : t
                          )
                        );
                      }}
                      className="inline-flex items-center gap-1 rounded-lg border border-rose-500/30 bg-rose-500/10 px-2.5 py-1 text-rose-300 hover:bg-rose-500/20"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      Clear All Cookies
                    </button>
                  </div>
                  {(snap.cookies || []).length === 0 && <p className="text-zinc-400">No cookies stored in this virtual tab.</p>}
                  {(snap.cookies || []).map((c) => (
                    <div
                      key={`${c.domain}:${c.path}:${c.name}`}
                      className="mono flex flex-wrap items-center justify-between gap-2 rounded-lg border border-white/10 bg-zinc-950 px-3 py-2 text-[11px]"
                    >
                      <div className="min-w-0 flex-1">
                        <span className="font-semibold text-emerald-300">{c.name}</span>
                        <span className="text-zinc-400">=</span>
                        <span className="break-all text-zinc-200">{c.value}</span>
                        <span className="ml-2 text-zinc-500">
                          ({c.domain}
                          {c.path} · SameSite={SAME_SITE_LABELS[c.same_site] || "Lax"}
                          {c.secure ? " · Secure" : ""}
                          {c.http_only ? " · HttpOnly" : ""})
                        </span>
                      </div>
                    </div>
                  ))}
                </div>
              )}

              {view === "raw" && (
                <pre className="mono max-h-[560px] overflow-auto rounded-xl border border-white/10 bg-zinc-950 p-4 text-xs text-zinc-200">
                  {snap.body_text || "(binary payload)"}
                </pre>
              )}
            </div>
          </>
        )}
      </main>
    </div>
  );
}
