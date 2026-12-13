export const PRIVACY_ALIAS_PATTERN =
  "sx-(?:ip4p|ip4u|ip6p|ip6u|host|sec|meta|email|phone|id|card|person|addr|date|acct|url|term)-[a-z2-7]{12}";

const completeAlias = new RegExp(`^${PRIVACY_ALIAS_PATTERN}$`);

export function isPrivacyAlias(value: string): boolean {
  return completeAlias.test(value);
}
