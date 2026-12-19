import { FormField } from "../../shared/patterns";
import { Button, Checkbox, Input, Textarea } from "../../shared/ui/Controls";
import { isWindows } from "../../api";
import { useI18n, translateBackendText } from "../../shared/i18n";
import type { HostFormModel } from "./useHostForm";

export function ProxyFields({ proxy, busy }: { proxy: HostFormModel["proxy"]; busy: boolean }) {
  const { t, locale } = useI18n();
  const { input, change, loading, inspect, review, setTrusted, error } = proxy;
  const disabled = busy || loading;
  return (
    <div className="inset-group host-proxy">
      <div className="inset-block">
        <FormField htmlFor="proxy-command" label={t("本机代理命令", "Local proxy command")}>
          <Textarea
            rows={2}
            id="proxy-command"
            className="mono"
            value={input.command}
            disabled={disabled}
            required
            autoComplete="off"
            spellCheck={false}
            placeholder={
              isWindows
                ? '"C:\\Program Files\\cloudflared\\cloudflared.exe" access ssh --hostname %h'
                : "cloudflared access ssh --hostname %h"
            }
            onChange={(e) => change({ command: e.target.value.replace(/[\r\n]+/g, " ") })}
          />
        </FormField>
        {input.command.includes("%n") && (
          <FormField htmlFor="proxy-alias" label={t("原始别名 (%n)", "Original alias (%n)")}>
            <Input
              id="proxy-alias"
              value={input.alias ?? ""}
              disabled={disabled}
              onChange={(e) => change({ alias: e.target.value })}
            />
          </FormField>
        )}
        <p className="footnote">
          {t(
            "程序以你的本机权限运行，不经过 Shell。请核实程序和外部配置，参数中不要填写任何凭据。支持 %h、%p、%r、%n 和 %%。",
            "Runs locally with your permissions, without a shell. Verify the program and its external configuration. Never put credentials in arguments. Supports %h, %p, %r, %n and %%.",
          )}
        </p>
        {isWindows && (
          <p className="footnote">
            {t(
              "仅支持本机 .exe。系统目录和 OpenSSH 目录以外的程序请填写绝对路径，含空格时加双引号。",
              "Use a local .exe. Outside the Windows system and OpenSSH directories, enter the full path and quote it if it contains spaces.",
            )}
          </p>
        )}
        <Button
          size="sm"
          loading={proxy.inspecting} disabled={disabled || !input.command.trim()}
          onClick={() => void inspect()}
        >
          {t("核对程序与参数", "Review program and arguments")}
        </Button>
        {proxy.targetChanged && (
          <span role="status" className="footnote">
            {t(
              "目标已更改，请重新核对程序与参数。",
              "Target changed. Review the program and arguments again.",
            )}
          </span>
        )}
        {review && (
          <div className="mono proxy-argv">
            <span>{t("实际执行程序", "Resolved executable")}</span>
            <strong>{review.path}</strong>
            {Boolean(review.args?.length) && <span>{t("展开后的参数", "Expanded arguments")}</span>}
            {review.args?.map((arg, i) => (
              <div key={i}>
                {i + 1}. {JSON.stringify(arg)}
              </div>
            ))}
          </div>
        )}
        {(review || input.trust) && (
          <label className="proxy-trust">
            <Checkbox
              disabled={disabled}
              checked={Boolean(input.trust)}
              onChange={(e) => setTrusted(e.target.checked)}
            />
            {t(
              "保存后信任此配置，允许按主机策略连接",
              "Trust this configuration on save, subject to host policy",
            )}
          </label>
        )}
        {!input.trust && (
          <p className="footnote">
            {t(
              "默认仅保存配置。核对后可测试本次连接，测试不会授予后续权限。",
              "Saving alone will not enable the proxy. After review, a connection test applies only to this draft.",
            )}
          </p>
        )}
        {error && (
          <p role="alert" className="msg-error">
            {translateBackendText(error, locale)}
          </p>
        )}
      </div>
    </div>
  );
}
