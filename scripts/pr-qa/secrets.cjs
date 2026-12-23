'use strict';

// The credentials of the QA pass (docs/PR-QA.md): which ones a step may hold, and how to keep them out
// of what it writes. report.cjs scrubs the agent's report and the comment with these; browse.cjs
// refuses an argument that holds one, or a piece of one, so an agent cannot type a key into the app or a
// file name.

// Credentials an agent step may hold. Their values are found wherever they appear.
const SECRET_NAMES = [
  'ANTHROPIC_API_KEY',
  'CLAUDE_CODE_OAUTH_TOKEN',
  'OPENAI_API_KEY',
  'CODEX_API_KEY',
  'GH_TOKEN',
  'GITHUB_TOKEN',
];
// Shorter values are not credentials, and replacing them would garble ordinary text.
const MIN_SECRET = 8;
// And anything shaped like one.
const SECRET_SHAPES = [
  /sk-ant-[A-Za-z0-9_-]{16,}/g,
  /sk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{32,}/g,
  /gh[pousr]_[A-Za-z0-9]{30,}/g,
  /github_pat_[A-Za-z0-9_]{30,}/g,
  /eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}/g,
  /\b(Bearer|Basic) [A-Za-z0-9._~+/=-]{16,}/g,
];

// secretValues lists the credentials in the environment, and the extra values given.
function secretValues(extra = []) {
  return [...SECRET_NAMES.map((name) => process.env[name]), ...extra].filter(
    (value) => typeof value === 'string' && value.length >= MIN_SECRET,
  );
}

// redact replaces every credential in text and counts them, without ever printing one.
function redact(text, extra = []) {
  let count = 0;
  let clean = text;
  for (const value of secretValues(extra)) {
    const parts = clean.split(value);
    count += parts.length - 1;
    clean = parts.join('[redacted]');
  }
  for (const shape of SECRET_SHAPES) {
    clean = clean.replace(shape, () => {
      count++;
      return '[redacted]';
    });
  }
  return {clean, count};
}

// holdsSecret tells whether text holds a credential of the environment or anything shaped like one.
const holdsSecret = (text) => redact(String(text)).count > 0;

// This many characters in a row of a credential are enough to refuse an argument: an agent that was
// talked into passing a part of a key, such as ${ANTHROPIC_API_KEY:7}, would give most of it away.
const PIECE = 12;

// pieces lists every run of PIECE characters in value, or value itself when it is shorter.
const pieces = (value) =>
  value.length <= PIECE
    ? [value]
    : Array.from({length: value.length - PIECE + 1}, (_, start) =>
        value.slice(start, start + PIECE),
      );

// holdsPieceOfSecret tells whether text holds a piece of a credential of the environment. Only the
// browser helper refuses on this; the scrubber replaces whole values.
function holdsPieceOfSecret(text) {
  const haystack = String(text);
  return secretValues().some((value) => pieces(value).some((piece) => haystack.includes(piece)));
}

// withoutSecrets returns a copy of the environment without the credentials, for child programs.
function withoutSecrets(environment) {
  return Object.fromEntries(
    Object.entries(environment).filter(([name]) => !SECRET_NAMES.includes(name)),
  );
}

module.exports = {SECRET_NAMES, holdsPieceOfSecret, holdsSecret, redact, withoutSecrets};
