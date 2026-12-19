// OpenSSH client flags that consume the following argument token.
const SSH_VALUE_FLAGS = new Set([
  "-B",
  "-b",
  "-c",
  "-D",
  "-E",
  "-e",
  "-F",
  "-I",
  "-i",
  "-J",
  "-L",
  "-l",
  "-m",
  "-O",
  "-o",
  "-p",
  "-P",
  "-Q",
  "-R",
  "-S",
  "-W",
  "-w",
]);

export function parseSSHCommand(raw: string): {
  user?: string;
  address?: string;
  port?: string;
  privateKeyPath?: string;
  jump?: string;
} | null {
  const trimmed = raw.trim();
  // Quick paste must not turn a proxy route into a direct connection.
  if (!trimmed || /proxy(command|jump)\s*[=\s]/i.test(trimmed)) return null;
  const tokens = trimmed.match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g)?.map((t) =>
    t.replace(/^["']|["']$/g, ""),
  );
  if (!tokens?.length) return null;
  let i = tokens[0] === "ssh" ? 1 : 0;
  let user: string | undefined;
  let address: string | undefined;
  let port: string | undefined;
  let privateKeyPath: string | undefined;
  let jump: string | undefined;
  let endOfOptions = false;
  while (i < tokens.length) {
    const tok = tokens[i];
    if (!endOfOptions && tok === "--") {
      endOfOptions = true;
      i++;
      continue;
    }
    if (!endOfOptions && tok.startsWith("-") && tok.length >= 2) {
      const flag = tok.slice(0, 2);
      const inlineVal = tok.length > 2 ? tok.slice(2) : "";
      if (SSH_VALUE_FLAGS.has(flag)) {
        const val = inlineVal || (i + 1 < tokens.length ? tokens[++i] : "");
        if (flag === "-p" && val) port = val;
        else if (flag === "-l" && val) user = val;
        else if (flag === "-i" && val) privateKeyPath = val;
        else if (flag === "-J" && val) jump = val;
      }
      i++;
      continue;
    }
    if (!address) {
      let target = tok;
      if (target.startsWith("ssh://")) {
        target = target.slice("ssh://".length).replace(/\/.*$/, "");
      }
      const at = target.lastIndexOf("@");
      if (at > 0) {
        user = user || target.slice(0, at);
        address = target.slice(at + 1);
      } else {
        address = target;
      }
      // Only brackets disambiguate an IPv6 address followed by a port.
      const bracketed = address.match(/^\[([^\]]+)\](?::(\d+))?$/);
      const hostPort = address.match(/^([^:]+):(\d+)$/);
      if (bracketed) {
        address = bracketed[1];
        port = port || bracketed[2];
      } else if (hostPort) {
        address = hostPort[1];
        port = port || hostPort[2];
      }
    }
    i++;
  }
  if (!address && !user && !port && !privateKeyPath && !jump) return null;
  return { user, address, port, privateKeyPath, jump };
}
