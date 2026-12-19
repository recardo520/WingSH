import "../shared/styles/index.css";
import { useLayoutEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { applyTheme } from "../shared/theme/applyTheme";
import { getTheme, themes, type ThemeId } from "../shared/theme/registry";
import type { ResolvedTheme } from "../shared/theme/types";
import { Button, Checkbox, IconButton, Input, LinkButton, Segment, SegmentedControl, Select, Textarea } from "../shared/ui/Controls";
import { DataTable, FormField, SearchInput, Toolbar, ValidatedInputField } from "../shared/patterns";
import { Modal } from "../shared/patterns/Modal";
import { ActionMenu } from "../shared/ui/ActionMenu";
import { Switch } from "../shared/ui/Switch";
import { Icon } from "../shared/ui/Icon";
import "./preview.css";

function Components() {
  const [themeId, setTheme] = useState<ThemeId>(themes[0].id);
  const [resolvedTheme, setMode] = useState<ResolvedTheme>("light");
  const [query, setQuery] = useState("");
  const [name, setName] = useState("");
  const [note, setNote] = useState("");
  const [disabled, setDisabled] = useState(false);
  const [action, setAction] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [compact, setCompact] = useState(false);
  useLayoutEffect(() => applyTheme({ themeId, resolvedTheme }), [themeId, resolvedTheme]);

  const colors = Object.entries(getTheme(themeId)[resolvedTheme].ui)
    .filter(([key]) => key.includes(query.trim().toLowerCase()));

  return (
    <main className="preview">
      <Toolbar layout="split">
        <h1>WingSH · 组件预览</h1>
        <Toolbar>
          <Select aria-label="主题" value={themeId} onChange={e => setTheme(getTheme(e.target.value).id)}>
            {themes.map(t => <option key={t.id} value={t.id}>{t.zh}</option>)}
          </Select>
          <SegmentedControl role="radiogroup" aria-label="显示模式">
            {(["light", "dark"] as const).map(mode =>
              <Segment key={mode} role="radio" aria-checked={mode === resolvedTheme} onClick={() => setMode(mode)}>
                {mode === "light" ? "浅色" : "深色"}
              </Segment>)}
          </SegmentedControl>
        </Toolbar>
      </Toolbar>
      <section>
        <Toolbar layout="split">
          <h2>按钮与操作状态</h2>
          <Toolbar>禁用操作 <Switch label="禁用操作" checked={disabled} onChange={setDisabled} /></Toolbar>
        </Toolbar>
        <Toolbar>
          {(["primary", "secondary", "plain", "warn", "danger", "plain-danger"] as const).map(variant =>
            <Button key={variant} variant={variant} disabled={disabled} onClick={() => setAction(variant)}>{variant}</Button>)}
          <Button size="xs" disabled={disabled} onClick={() => setAction("xs")}>紧凑</Button>
          <Button size="sm" disabled={disabled} onClick={() => setAction("sm")}>小按钮</Button>
          <Button loading>处理中…</Button>
          <IconButton aria-label="清除操作记录" disabled={disabled} onClick={() => setAction("")}>
            <Icon name="close" />
          </IconButton>
          <LinkButton disabled={disabled} onClick={() => setAction("文字按钮")}>文字按钮</LinkButton>
          <ActionMenu label="更多操作" items={[
            { label: "清除操作记录", disabled: !action, onSelect: () => setAction("") },
            { label: "重置表单", disabled, onSelect: () => setConfirm(true) },
          ]} />
          <output>{action && "已点击 " + action}</output>
        </Toolbar>
      </section>
      <section>
        <Toolbar layout="split">
          <h2>表单与校验</h2>
          <LinkButton tone="subtle" disabled={disabled} onClick={() => setConfirm(true)}>重置表单</LinkButton>
        </Toolbar>
        <div className="preview-fields">
          <ValidatedInputField id="name" label="名称" error={!name.trim() ? "请输入名称" : undefined}
            value={name} onChange={e => setName(e.target.value)} required />
          <FormField wrapLabel label="只读"><Input readOnly value={themeId} /></FormField>
          <FormField wrapLabel label="禁用"><Input disabled value="不可编辑" /></FormField>
        </div>
        <FormField htmlFor="note" label="备注">
          <Textarea id="note" rows={2} placeholder="输入多行文本" value={note} onChange={e => setNote(e.target.value)} />
        </FormField>
        {confirm && (
          <Modal title="重置表单" close={() => setConfirm(false)} size="sm">
            <div className="dialog-body">清空预览中输入的名称和备注？</div>
            <div className="dialog-foot">
              <Button onClick={() => setConfirm(false)}>取消</Button>
              <Button variant="danger" onClick={() => {
                setName("");
                setNote("");
                setConfirm(false);
              }}>清空</Button>
            </div>
          </Modal>
        )}
      </section>
      <section>
        <Toolbar layout="split">
          <h2>主题颜色</h2>
          <Toolbar>
            <label><Checkbox checked={compact} onChange={e => setCompact(e.target.checked)} /> 紧凑表格</label>
            <SearchInput aria-label="查找颜色" placeholder="查找变量" value={query} onChange={e => setQuery(e.target.value)}
              clearAction={query ? { label: "清空筛选", onClick: () => setQuery("") } : undefined} />
          </Toolbar>
        </Toolbar>
        <DataTable compact={compact} aria-label="主题颜色" headers={<>
          <th scope="col">颜色</th><th scope="col">变量</th><th scope="col">当前值</th>
        </>}>
          {colors.map(([key, color]) => <tr key={key}>
            <td><span className="swatch" style={{ backgroundColor: "var(--" + key + ")" }} /></td>
            <td className="mono">--{key}</td><td className="mono">{color}</td>
          </tr>)}
          {!colors.length && <tr><td colSpan={3}>没有匹配的颜色</td></tr>}
        </DataTable>
      </section>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(<Components />);
