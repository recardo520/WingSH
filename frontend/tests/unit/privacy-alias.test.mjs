import assert from 'node:assert/strict';
import { test } from 'node:test';
import { isPrivacyAlias } from '../../src/shared/lib/privacyAlias.ts';

test('complete compact aliases are selectable without accepting names or damaged identifiers', () => {
  for (const kind of ['sec', 'meta', 'host', 'ip4p', 'ip4u', 'ip6p', 'ip6u', 'email', 'phone', 'id', 'card', 'person', 'addr', 'date', 'acct', 'url', 'term']) {
    const alias = `sx-${kind}-k3v6x2mq7n4p`;
    assert.equal(isPrivacyAlias(alias), true, kind);
    for (const invalid of [alias.slice(0, -1), `${alias}x`, `x${alias}`, `${alias}-prod`, alias.toUpperCase()]) {
      assert.equal(isPrivacyAlias(invalid), false, invalid);
    }
  }
  for (const invalid of ['host-prod', 'sec-web', 'sx-sec-000000000000', 'sdxv1-secret-12345678-1234567890abcdef12345678']) {
    assert.equal(isPrivacyAlias(invalid), false, invalid);
  }
});
