const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || "playwright");

function button(page, name) {
  return page.getByRole("button", { name, exact: true });
}

function appearance(locator) {
  return locator.evaluate(element => {
    const css = getComputedStyle(element);
    return Object.fromEntries([
      "height", "fontSize", "fontWeight", "paddingInline", "borderRadius",
      "backgroundColor", "borderColor", "color", "opacity", "boxShadow",
    ].map(key => [key, css[key]]));
  });
}

async function buttonContrast(locator) {
  return locator.evaluate(element => {
    // Composite translucent button colors over the preview panel before measuring.
    const ctx = document.createElement("canvas").getContext("2d");
    const paint = color => {
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 1, 1);
    };
    const luminance = () => {
      const [r, g, b] = Array.from(ctx.getImageData(0, 0, 1, 1).data, channel => {
        const v = channel / 255;
        return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const css = getComputedStyle(element);
    paint(getComputedStyle(element.closest("section")).backgroundColor);
    paint(css.backgroundColor);
    const bg = luminance();
    paint(css.color);
    const fg = luminance();
    return (Math.max(bg, fg) + 0.05) / (Math.min(bg, fg) + 0.05);
  });
}

// A dark dialog can have a different field surface from the page on the same theme.
async function fieldAppearance(locator) {
  const { backgroundColor, ...shared } = await appearance(locator);
  const expected = await locator.evaluate(element => {
    const sample = document.createElement("span");
    sample.style.backgroundColor = "var(--control-surface)";
    element.parentElement.append(sample);
    const color = getComputedStyle(sample).backgroundColor;
    sample.remove();
    return color;
  });
  assert.equal(backgroundColor, expected);
  return shared;
}

async function checkFieldStates(input, surface = input) {
  await input.blur();
  await input.page().mouse.move(0, 0);
  const idle = await appearance(surface);
  await input.hover();
  const hover = await appearance(surface);
  assert.notEqual(hover.borderColor, idle.borderColor, "Hover must highlight " + input);
  await input.focus();
  const focused = await fieldAppearance(surface);
  assert.notEqual(focused.borderColor, hover.borderColor, "Focus must highlight " + input);
  assert.notEqual(focused.boxShadow, idle.boxShadow, "Missing focus ring on " + input);
  return focused;
}

async function verify(preview, app, url) {
  await preview.goto(url + "components.html");
  const name = preview.getByRole("textbox", { name: "名称", exact: true });
  await name.waitFor();
  assert.equal(await name.getAttribute("aria-describedby"), await preview.getByRole("alert").getAttribute("id"));
  await name.fill("WingSH");
  assert.equal(await preview.getByRole("alert").count(), 0);
  assert.equal(await name.getAttribute("aria-describedby"), null);
  await button(preview, "重置表单").click();
  await preview.getByRole("dialog").waitFor();
  await preview.keyboard.press("Escape");
  await preview.getByRole("dialog").waitFor({ state: "hidden" });
  assert.equal(await name.inputValue(), "WingSH");
  await button(preview, "更多操作").click();
  await button(preview, "重置表单").last().click();
  await button(preview, "清空").click();
  assert.equal(await name.inputValue(), "");
  const filter = preview.getByLabel("查找颜色");
  await filter.fill("bg-sheet");
  assert.equal(await preview.locator("tbody tr").count(), 1);
  await button(preview, "清空筛选").click();
  assert.equal(await filter.inputValue(), "");
  await preview.getByRole("radio", { name: "浅色" }).press("ArrowRight");
  assert.equal(await preview.getByRole("radio", { name: "深色" }).getAttribute("aria-checked"), "true");
  const themes = await preview.getByLabel("主题", { exact: true }).locator("option").evaluateAll(options => options.map(o => o.value));
  const primary = button(preview, "primary");
  const disable = preview.getByRole("switch", { name: "禁用操作" });
  await app.goto(url);
  for (const id of themes) {
    await preview.getByLabel("主题", { exact: true }).selectOption(id);
    for (const [mode, label] of [["light", "浅色"], ["dark", "深色"]]) {
      await preview.getByRole("radio", { name: label }).click();
      await app.evaluate(({ id, mode }) => {
        localStorage.setItem("wingsh.themeId", id);
        localStorage.setItem("wingsh.themeMode", mode);
      }, { id, mode });
      await app.reload();
      const expand = button(app, "展开侧栏");
      await expand.waitFor();
      const add = app.locator(".sidebar").getByRole("button", { name: "新建项目", exact: true, includeHidden: true });
      assert.equal(await add.evaluate(element => {
        element.focus();
        return element === document.activeElement;
      }), false);
      await expand.click();
      await add.click();
      const create = button(app, "创建项目");
      await create.waitFor();
      for (const page of [preview, app]) {
        assert.equal(await page.locator("html").getAttribute("data-theme-id"), id);
        assert.equal(await page.locator("html").getAttribute("data-theme"), mode);
      }
      await disable.click();
      assert.ok(await primary.isDisabled() && await create.isDisabled());
      assert.deepEqual(await appearance(create), await appearance(primary), id + " " + mode + " disabled");
      await disable.click();
      const workspace = app.locator("#workspace-name");
      await workspace.fill("WingSH");
      assert.ok(await primary.isEnabled() && await create.isEnabled());
      assert.deepEqual(await appearance(create), await appearance(primary), id + " " + mode + " enabled");
      const normal = await appearance(primary);
      await primary.hover();
      await create.hover();
      assert.notEqual((await appearance(primary)).backgroundColor, normal.backgroundColor);
      assert.deepEqual(await appearance(create), await appearance(primary), id + " " + mode + " hover");
      for (const variant of ["warn", "danger"]) {
        const action = button(preview, variant);
        await action.hover();
        const ratio = await buttonContrast(action);
        assert.ok(ratio >= 4.5, id + " " + mode + " " + variant + " hover contrast " + ratio.toFixed(2));
      }
      const loading = button(preview, "处理中…");
      assert.ok(await loading.isDisabled());
      assert.equal(await loading.getAttribute("aria-busy"), "true");
      assert.equal(await loading.evaluate(el => getComputedStyle(el).cursor), "progress");
      await name.fill("WingSH");
      const focus = await checkFieldStates(name);
      assert.deepEqual(await checkFieldStates(workspace), focus, id + " " + mode + " input focus");
      for (const control of [preview.locator("#note"), preview.getByLabel("主题", { exact: true }), filter]) {
        const state = await checkFieldStates(control, control === filter ? preview.locator(".search-input") : control);
        assert.equal(state.borderColor, focus.borderColor);
        assert.equal(state.boxShadow, focus.boxShadow);
      }
      await name.fill("   ");
      assert.equal(await name.getAttribute("aria-invalid"), "true");
      assert.equal(await name.getAttribute("aria-describedby"), "name-error");
      const error = await fieldAppearance(name);
      assert.notEqual(error.borderColor, focus.borderColor);
      assert.equal(error.borderColor, (await appearance(preview.getByRole("alert"))).color);
      assert.ok(await app.getByRole("dialog").evaluate(dialog => dialog.scrollWidth <= dialog.clientWidth));
      await workspace.clear();
      await button(app, "取消").click();
      await app.getByRole("dialog").waitFor({ state: "hidden" });
      await button(app, "连接库").click();
      await button(app.locator('[aria-label="连接库"]'), "添加连接").click();
      await button(app, "SSH 服务器").click();
      await button(app, "保存主机").click();
      const hostName = app.locator("#host-name");
      assert.equal(await hostName.getAttribute("aria-invalid"), "true");
      assert.deepEqual(await fieldAppearance(hostName), error, id + " " + mode + " input error");
      await button(app, "取消").click();
      await app.getByRole("dialog").waitFor({ state: "hidden" });
      assert.ok(await preview.locator(".swatch").evaluateAll(nodes =>
        nodes.length > 0 && nodes.every(n => getComputedStyle(n).backgroundColor !== "rgba(0, 0, 0, 0)")));
    }
  }
  await button(app, "隐私防护").click();
  const views = app.getByRole("tablist", { name: "隐私防护视图" });
  const overview = views.getByRole("tab", { name: "防护总览" });
  const mappings = views.getByRole("tab", { name: /替换明细/ });
  await overview.press("ArrowRight");
  await mappings.waitFor();
  assert.equal(await mappings.getAttribute("aria-selected"), "true");
  assert.ok(await mappings.evaluate(el => document.activeElement === el));
  await mappings.press("Home");
  assert.equal(await overview.getAttribute("aria-selected"), "true");
  await app.evaluate(() => localStorage.setItem("wingsh.language", "en"));
  await app.reload();
  await button(app, "Library").click();
  const row = app.locator(".lib-row").filter({ hasText: "Disconnected" }).first();
  const status = row.getByText("Disconnected", { exact: true });
  assert.ok(await status.evaluate(el => {
    const text = document.createRange();
    text.selectNodeContents(el);
    return text.getClientRects().length === 1;
  }), "Disconnected should fit on one line at 860px");
  assert.ok(await row.locator(".lib-actions").evaluate(el => {
    const [connect, more] = el.querySelectorAll("button");
    return more.getBoundingClientRect().top < connect.getBoundingClientRect().bottom;
  }), "connection actions should stay on one line at 860px");
  await button(app.locator(".host-library"), "Add connection").click();
  await button(app, "SSH server").click();
  await app.locator("#host-policy").selectOption("confirm");
  const summary = app.locator(".host-policy-summary");
  assert.match(await summary.textContent(), /7 read-only checks auto-approved/);
  assert.ok(await summary.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().bottom <= innerHeight));
  console.log("PASS: keyboard, menu, dialog, hover, focus, error, disabled and loading states across " + themes.length * 2 + " palettes");
}

(async () => {
  const { createServer } = await import("vite");
  const server = await createServer({
    configFile: path.join(__dirname, "../fixtures/privacy-vite.config.mts"),
    server: { host: "127.0.0.1", port: 5194, strictPort: true },
  });
  let browser;
  try {
    await server.listen();
    browser = await chromium.launch({ executablePath: process.env.WINGSH_CHROME || undefined });
    const ctx = await browser.newContext({ locale: "zh-CN", reducedMotion: "reduce", viewport: { width: 860, height: 600 } });
    ctx.setDefaultTimeout(7500);
    const errors = [];
    ctx.on("weberror", error => errors.push(error.error().message));
    await verify(await ctx.newPage(), await ctx.newPage(), server.resolvedUrls.local[0]);
    assert.deepEqual(errors, []);
  } finally {
    await browser?.close();
    await server.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
