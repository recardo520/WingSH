import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  formatTemplate,
  message,
  backendMessage,
  renderMessage,
  tr,
  translateBackendText,
  translateRiskMessage,
  useI18nStore,
} from '../../src/shared/i18n/index.ts';
import { dateBucketLabel } from '../../src/shared/lib/timeGroups.ts';

test('i18n store switches between zh-CN, en, and system cleanly', () => {
  const store = useI18nStore.getState();
  store.setSystemLocale('zh-CN');
  store.setLanguageMode('system');
  assert.equal(useI18nStore.getState().locale, 'zh-CN');
  assert.equal(tr('设置', 'Settings'), '设置');
  assert.equal(dateBucketLabel('today'), '今天');

  store.setLanguageMode('en');
  assert.equal(useI18nStore.getState().locale, 'en');
  assert.equal(tr('设置', 'Settings'), 'Settings');
  assert.equal(tr('共 {n} 项', '{n} items', { n: 3 }), '3 items');
  assert.equal(dateBucketLabel('today'), 'Today');
  assert.equal(dateBucketLabel('yesterday'), 'Yesterday');
  assert.equal(dateBucketLabel('earlier'), 'Earlier');

  store.setSystemLocale('en');
  store.setLanguageMode('system');
  assert.equal(useI18nStore.getState().locale, 'en');

  // Restore default state for other tests
  store.setSystemLocale('zh-CN');
  store.setLanguageMode('system');
});

test('template interpolation preserves missing keys and replaces provided vars', () => {
  assert.equal(formatTemplate('Hello {name} ({count})', { name: 'WingSH', count: 2 }), 'Hello WingSH (2)');
  assert.equal(formatTemplate('Keep {unknown}', {}), 'Keep {unknown}');
});

test('existing feedback is re-rendered in either language without changing user data', () => {
  const error = message('复制失败：{error}', 'Copy failed: {error}', {
    error: backendMessage('原文件哈希已变化'),
  });
  assert.equal(renderMessage(error, 'zh-CN'), '复制失败：原文件哈希已变化');
  assert.equal(renderMessage(error, 'en'), 'Copy failed: The original file hash has changed.');
  assert.equal(renderMessage(error, 'zh-CN'), '复制失败：原文件哈希已变化');
  // Parameter values are user data unless explicitly marked as backend messages.
  const name = '原文件哈希已变化';
  assert.equal(renderMessage(message('主机：{name}', 'Host: {name}', { name }), 'en'), `Host: ${name}`);
  assert.equal(renderMessage('unrecognized remote stderr: 配置错误', 'en'), 'unrecognized remote stderr: 配置错误');
  assert.equal(renderMessage(backendMessage('当前文件不匹配该变更的写后哈希，拒绝覆盖后续修改'), 'en'),
    'The current file does not match the post-write hash for this change. Later modifications will not be overwritten.');
  assert.equal(renderMessage(backendMessage('该主机仍有未决任务，暂不可清理文件备份'), 'en'),
    'This host still has unresolved jobs. File backups cannot be purged yet.');
});

test('risk and backend message translators localize deterministic messages to English', () => {
  assert.equal(
    translateRiskMessage('删除、权限、提权或系统变更命令：rm', 'en'),
    'Deletion, permission, privilege escalation, or system-change command: rm',
  );
  assert.equal(
    translateRiskMessage('未发现已知风险模式；这不代表脚本只读或安全', 'en'),
    'No known risk patterns detected; this does not guarantee the script is read-only or safe.',
  );
  assert.equal(
    translateRiskMessage('删除、权限、提权或系统变更命令：rm', 'zh-CN'),
    '删除、权限、提权或系统变更命令：rm',
  );
  assert.equal(
    translateBackendText('SFTP 操作需要已就绪的 SSH 连接', 'en'),
    'An active SSH connection is required for SFTP operations.',
  );
  assert.equal(
    translateBackendText('CLI 已安装；若 AI 提示找不到 wingsh，请将 /Users/me/.local/bin 加入终端 PATH 并重新打开 AI 工具。', 'en'),
    'CLI installed. If your AI tool cannot find wingsh, add /Users/me/.local/bin to PATH and reopen the AI tool.',
  );
});
