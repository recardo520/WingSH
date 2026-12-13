// Isolated desktop-service fixture. No SSH, IPC, real settings or model downloads.
const hosts = [
  { id: "host-dev", name: "开发环境", address: "192.0.2.21", port: 22, user: "deploy", policy: "confirm", production: false, fingerprint: "SHA256:fixture" },
  { id: "host-prod", name: "生产环境", address: "192.0.2.35", port: 22, user: "deploy", policy: "confirm", production: true, fingerprint: "SHA256:fixture" },
];
let config = { mode: "off", scope: "all", host_ids: [] as string[], redact_secrets: true, redact_network: false, redact_pii: false, model_score: 0.8, allow_terms: [] as { value: string; category: "pii" | "network"; host_id?: string }[], hide_host_meta: false, custom_terms: [] as string[], revision: 1 };
let model = { state: "not_installed", version: "astrlink-guard-fixture", download_bytes: 39769959, installed_bytes: 39769959, downloaded_bytes: 0, error: "", detail: "", backend: "", backend_detail: "", cache_bytes: 0 };
const failures = { load: false, save: false, install: false, status: false };
let installPoll = 0;
const calls: { method: string; args: unknown[] }[] = [];
Object.assign(window, { privacyFixture: { calls } });
window.addEventListener("message", (event) => {
  if (event.origin === location.origin && event.data?.privacyFailures) Object.assign(failures, event.data.privacyFailures);
  if (event.origin === location.origin && event.data?.privacyBackend) Object.assign(model, event.data.privacyBackend);
});
function fail(message: string): never { throw { cause: { code: "FIXTURE_FAILURE", message: `隔离测试：${message}` } }; }
function effective(host: typeof hosts[number]) {
  return config.mode !== "off" && (config.scope === "all" || config.scope === "production" && host.production || config.scope === "selected" && config.host_ids.includes(host.id));
}
export const Events = { On: () => () => {} };
export const Call = { async ByName(full: string, ...args: any[]) {
  const method = full.split(".").at(-1)!;
  calls.push({ method, args });
  switch (method) {
    case "SetLanguage": return;
    case "Snapshot": return { snapshot: {
      privacy: { mode: config.mode, scope: config.scope, revision: config.revision },
      hosts: hosts.map((host) => ({ ...host, privacy_enabled: effective(host), privacy_mode: effective(host) ? config.mode : "off" })),
      workspaces: [{ id: "ws-dev", name: "开发项目", host_ids: ["host-dev"] }],
      deleted_hosts: [], connections: [], jobs: [], pending_approvals: [], approval_grants: [], trust: [], authentication: [], sleep_held: false,
    }, notification_notice: "" };
    case "Terminals": return { items: [] };
    case "PrivacyStats": return { stats_generation: 1, mapping_epoch: 1, dedup_scope: "session", window: "7d", process_id: "p1", generated_at: new Date().toISOString(), timezone: "UTC", window_includes: "7d", retention_days: 90, protected_hosts: hosts.filter(effective).length, total_hits: 0, rule_hits: 0, model_hits: 0, joint_hits: 0, model_only_hits: 0, custom_hits: 0, total_restored: 0, total_blocked: 0, previous_status: "no_data", previous_hits: 0, health: { incomplete: false, status: "ok", pending_rows: 0 }, mapper: { entries: 0, limit: 10000, bytes: 0, max_bytes: 4194304 }, categories: [], series: [], hosts: [], channels: [], guard_events: [], live_oldest_seq: 0, live_latest_seq: 0, live_events: [] };
    case "AppPrivacy": if (failures.load) fail("设置读取失败"); return structuredClone(config);
    case "SaveAppPrivacy":
      if (failures.save) fail("写盘失败");
      config = { ...structuredClone(args[0]), host_ids: args[0].scope === "selected" ? args[0].host_ids : [], revision: config.revision + 1 };
      return structuredClone(config);
    case "PreviewPrivacy": {
      const draft = args[0];
      if (draft.mode === "rules+model" && model.state !== "ready") fail("模型未就绪，请修复模型");
      let sample = args[1];
      if (draft.mode === "off") return sample;
      for (const term of draft.custom_terms) sample = sample.replaceAll(term, "sx-sec-nmkck54utszq");
      return sample.replace(/PASSWORD=[^\s]+/g, "PASSWORD=sx-sec-qhchz2wjwadb").replaceAll("张三", "sx-person-visfz7dohz6f");
    }
    case "PrivacyModelStatus":
      if (failures.status) fail("模型状态读取失败");
      if (installPoll > 0) {
        installPoll++;
        if (installPoll === 3) model = { ...model, state: "verifying", downloaded_bytes: model.download_bytes };
        if (installPoll >= 4) {
          model = { ...model, state: failures.install ? "error" : "ready", error: failures.install ? "隔离测试：模型校验失败，请修复" : "", detail: "", backend: "CoreML (automatic compute units)", cache_bytes: 73807658 };
          installPoll = 0;
        }
      }
      return structuredClone(model);
    case "InstallPrivacyModel": model = { ...model, state: "downloading", downloaded_bytes: 0, error: "", detail: "model/licenses/code-repositories/django__django/django/contrib/admin/static/admin/js/vendor/jquery/LICENSE.txt：HTTP 503；1 秒后重试（2/3）" }; installPoll = 1; return structuredClone(model);
    default: fail(`未覆盖的服务调用 ${method}`);
  }
} };
