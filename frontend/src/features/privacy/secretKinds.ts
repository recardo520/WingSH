import type { useI18n } from "../../shared/i18n";

export function isSecretFile(kind: string) {
  return kind === "file" || kind === "private_key" || kind === "certificate";
}

type Translate = ReturnType<typeof useI18n>["t"];

export function secretKinds(t: Translate): Record<string, string> {
  return {
    text: t("文本", "Text"),
    password: t("密码", "Password"),
    account_password: t("账号密码", "Username and password"),
    token: "Token",
    api_key: "API Key",
    private_key: t("私钥", "Private key"),
    certificate: t("证书", "Certificate"),
    file: t("文件", "File"),
  };
}

export function secretPolicies(t: Translate): Record<string, string> {
  return {
    follow: t("跟随主机", "Follow host"),
    confirm: t("始终审批", "Always ask"),
    deny: t("禁止 AI 使用", "Block AI"),
  };
}
