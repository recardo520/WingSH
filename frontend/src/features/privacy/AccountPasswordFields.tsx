import { FormField } from "../../shared/patterns";
import { Input } from "../../shared/ui/Controls";
import { useI18n } from "../../shared/i18n";

export function AccountPasswordFields({ name, disabled }: { name: string; disabled: boolean }) {
  const { t } = useI18n();
  return <>
    <FormField wrapLabel label={t("账号", "Username")}>
      <Input name={`${name}.username`} required disabled={disabled} maxLength={1024}
        autoComplete="off" autoCapitalize="none" spellCheck={false} />
    </FormField>
    <FormField wrapLabel label={t("密码", "Password")}>
      <Input name={`${name}.password`} type="password" required disabled={disabled} maxLength={16384}
        autoComplete="new-password" spellCheck={false} />
    </FormField>
  </>;
}
