// schedora/message-catalog: every string in the message catalog is sentence
// case with no exclamation marks (NFR-018, TSP §9 static checks).

/** Words that keep their capitals mid-sentence. */
const PROPER_WORDS = new Set([
  "Schedora",
  "Telegram",
  "Google",
  "ETB",
  "JPEG",
  "PNG",
  "PDF",
  "MB",
  "AM",
  "PM",
  "EAT",
  "ID",
  "QR",
  "TOTP",
  "PIN",
  "CBE",
  "Telebirr",
  "Birr",
  "Ethiopia",
  "I",
  "Safari",
  "Addis",
  "Ababa",
]);

/** Screen names that messages quote exactly. */
const PROPER_PHRASES = ["My bookings", "Add to Home Screen", "Home Screen", "Google Calendar"];

function stringValue(node) {
  if (node.type === "Literal" && typeof node.value === "string") {
    return node.value;
  }
  if (node.type === "TemplateLiteral" && node.expressions.length === 0) {
    return node.quasis.map((q) => q.value.cooked ?? "").join("");
  }
  return null;
}

function sentenceProblem(sentence, isFirst, text) {
  const words = sentence
    .split(/[\s,;:()"]+/)
    .filter(Boolean);
  const first = words[0];
  // A sentence may open with a placeholder ("{name} is ..."); continuation
  // fragments such as "and {count} more" follow other text.
  const opensWithPlaceholder = /^\{\w+\}/.test(sentence);
  const continuation = isFirst && /^(and|or) /.test(text);
  if (first && !opensWithPlaceholder && !continuation && /^[a-z]/.test(first)) {
    return "lowercase-start";
  }
  for (const word of words.slice(1)) {
    const bare = word.replace(/\{\w+\}/g, "").replace(/'s$/, "");
    if (/^[A-Z]/.test(bare) && !PROPER_WORDS.has(bare)) {
      return "title-case";
    }
  }
  return null;
}

export function sentenceCaseProblem(text) {
  if (text.includes("!")) {
    return "exclamation";
  }
  const plain = PROPER_PHRASES.reduce((t, phrase) => t.replaceAll(phrase, "Schedora"), text);
  const sentences = plain
    .split(/(?<=[.?])\s+/)
    .map((sentence) => sentence.replace(/[.?]$/, "").trim())
    .filter(Boolean);
  for (const [index, sentence] of sentences.entries()) {
    const problem = sentenceProblem(sentence, index === 0, text);
    if (problem) {
      return problem;
    }
  }
  return null;
}

const descriptions = {
  exclamation: "Messages never use exclamation marks.",
  "lowercase-start": "Messages start with a capital letter.",
  "title-case": "Messages are sentence case: only the first word and proper names are capitalised.",
};

export const messageCatalogRule = {
  meta: {
    type: "problem",
    docs: { description: "Message catalog entries are sentence case without exclamation marks." },
    schema: [],
    messages: {
      exclamation: "{{text}}: " + descriptions.exclamation,
      "lowercase-start": "{{text}}: " + descriptions["lowercase-start"],
      "title-case": "{{text}}: " + descriptions["title-case"],
    },
  },
  create(context) {
    return {
      Property(node) {
        const text = stringValue(node.value);
        if (text === null) {
          return;
        }
        const problem = sentenceCaseProblem(text);
        if (problem) {
          context.report({ node: node.value, messageId: problem, data: { text: JSON.stringify(text) } });
        }
      },
    };
  },
};

export const schedoraPlugin = {
  rules: { "message-catalog": messageCatalogRule },
};
