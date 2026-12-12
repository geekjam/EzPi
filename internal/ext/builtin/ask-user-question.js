// ask-user-question.js — the built-in structured questionnaire.
//
// Everything is JavaScript: the schema, validation, the response envelope, the
// dialog state machine, its layout, and its keys. The host only exposes generic
// primitives (pi.registerTool, ui().custom, pi.ui text helpers), so this file
// is also the worked example of what an extension can do (README.md §7.2).
//
// The behaviour mirrors @juicesharp/rpiv-ask-user-question: the envelope prose,
// the error codes, and the dialog keys are kept verbatim so a model that learned
// the tool in pi behaves the same here.

/**
 * The facade the host passed to the default export. Module-level layout helpers
 * reach it through ui(), because only the registration call receives `pi`.
 */
let api = null;

function ui() {
  if (!api) throw new Error("ask-user-question used before the extension loaded");
  return api.ui;
}

export default function (pi) {
  api = pi;
  applyDialogConfig(pi.config);
  pi.registerTool({
    name: "ask_user_question",
    description:
      "Ask the user one or more structured questions during execution. Use when you need to:\n" +
      "1. Gather user preferences or requirements\n" +
      "2. Clarify ambiguous instructions\n" +
      "3. Get decisions on implementation choices as you work\n" +
      "4. Offer choices to the user about what direction to take\n" +
      "\n" +
      "Usage notes:\n" +
      '- Users can type a custom answer via the automatically appended "Type something." row on every question or press Esc to abandon the questionnaire. Do NOT author "Other" or "Type something." labels yourself — reserved labels are rejected at runtime.\n' +
      '- Use multiSelect: true when multiple answers are valid. The "Type something." row is available on every question, including when options carry a `preview`.\n' +
      '- If you recommend a specific option, make that the first option in the list and add "(Recommended)" at the end of the label.\n' +
      "\n" +
      "Preview feature:\n" +
      "Use the optional `preview` field on options when presenting concrete artifacts that users need to visually compare:\n" +
      "- ASCII mockups of UI layouts or components\n" +
      "- Code snippets showing different implementations\n" +
      "- Diagram variations\n" +
      "- Configuration examples\n" +
      "\n" +
      "Preview content is rendered as markdown in a monospace box. Multi-line text with newlines is supported. When any option has a preview, the UI switches to a side-by-side layout with a vertical option list on the left and preview on the right. Do not use previews for simple preference questions where labels and descriptions suffice. Note: previews are only supported for single-select questions (not multiSelect).",
    promptSnippet: "Ask the user 1-4 structured questions (2-4 options each) when requirements are ambiguous",
    parameters: {
      type: "object",
      properties: {
        questions: {
          type: "array",
          minItems: 1,
          maxItems: MAX_QUESTIONS,
          description: "Questions to ask the user (1-4 questions)",
          items: {
            type: "object",
            properties: {
              question: {
                type: "string",
                description:
                  'The complete question to ask the user. Should be clear, specific, and end with a question mark. Example: "Which library should we use for date formatting?" If multiSelect is true, phrase it accordingly.',
              },
              header: {
                type: "string",
                maxLength: MAX_HEADER_LENGTH,
                description: `MAX ${MAX_HEADER_LENGTH} CHARACTERS — hard limit, requests over the limit are rejected. Very short chip/tag shown next to the question. Examples: "Auth method", "Library", "Approach".`,
              },
              options: {
                type: "array",
                minItems: MIN_OPTIONS,
                maxItems: MAX_OPTIONS,
                description:
                  "The available choices for this question. Must have 2-4 options. Each option should be a distinct, mutually exclusive choice (unless multiSelect is enabled). The 'Type something.' row is appended automatically — do NOT author it.",
                items: {
                  type: "object",
                  properties: {
                    label: {
                      type: "string",
                      maxLength: MAX_LABEL_LENGTH,
                      description: `MAX ${MAX_LABEL_LENGTH} CHARACTERS — hard limit, requests over the limit are rejected. The display text for this option that the user will see and select. Should be concise (1-5 words) and clearly describe the choice.`,
                    },
                    description: {
                      type: "string",
                      description:
                        "Explanation of what this option means or what will happen if chosen. Useful for providing context about trade-offs or implications.",
                    },
                    preview: {
                      type: "string",
                      description:
                        "Optional preview content rendered when this option is focused. Use for mockups, code snippets, or visual comparisons that help users compare options.",
                    },
                  },
                  required: ["label", "description"],
                },
              },
              multiSelect: {
                type: "boolean",
                default: false,
                description:
                  "Set to true to allow the user to select multiple options instead of just one. Use when choices are not mutually exclusive.",
              },
            },
            required: ["question", "header", "options"],
          },
        },
      },
      required: ["questions"],
    },

    async execute(args, ctx) {
      const typed = normalizeQuestionParams(args);
      if (!ctx.hasUI) {
        return buildToolResult(ERROR_NO_UI, { answers: [], cancelled: true, error: "no_ui" });
      }
      const validation = validateQuestionnaire(typed);
      if (!validation.ok) {
        return buildToolResult(validation.message, { answers: [], cancelled: true, error: validation.error });
      }
      const result = await runDialog(typed);
      const response = buildQuestionnaireResponse(result, typed);
      return { text: response.content[0].text, details: response.details };
    },

    renderCall(args) {
      const headers = (Array.isArray(args && args.questions) ? args.questions : [])
        .map((question) => (question && typeof question.header === "string" ? question.header : ""))
        .filter((header) => header.length > 0);
      const title = ui().bold("Ask");
      return { title: headers.length > 0 ? title + " " + headers.join(" · ") : title, lines: [] };
    },

    renderResult(result, options) {
      const details = result && isQuestionnaireResult(result.details) ? result.details : null;
      if (options && options.isError) {
        return { title: ui().fg("error", "✗ " + firstTextLine(result)), lines: [] };
      }
      const questions = recordedQuestions(options && options.args);
      return { title: receiptTitle(details, questions), lines: receiptBody(details, questions) };
    },
  });
}

export const EZPI_EXT_API = 1;

// ---------------------------------------------------------------------------
// Limits and reserved labels
// ---------------------------------------------------------------------------

export const MAX_QUESTIONS = 4;
const MIN_OPTIONS = 2;
const MAX_OPTIONS = 4;
const MAX_HEADER_LENGTH = 16;
const MAX_LABEL_LENGTH = 60;

/** Labels the dialog appends itself, plus "Other" for parity with pi. */
export const RESERVED_LABELS = ["Other", "Type something.", "Next"];
const RESERVED_LABEL_SET = new Set(RESERVED_LABELS);

export const NO_INPUT_PLACEHOLDER = "(no input)";
export const DECLINE_MESSAGE = "User declined to answer questions";
export const ENVELOPE_PREFIX = "User has answered your questions:";
export const ENVELOPE_SUFFIX = "You can now continue with the user's answers in mind.";
export const LABEL_TYPE_SOMETHING = "Type something.";
export const LABEL_NEXT = "Next";

export const ERROR_NO_UI = "Error: UI not available (running in non-interactive mode)";
export const ERROR_NO_QUESTIONS = "Error: At least one question is required";
export const ERROR_TOO_MANY_QUESTIONS = `Error: At most ${MAX_QUESTIONS} questions are allowed per invocation`;
export const ERROR_DUPLICATE_QUESTION = "Error: Question text must be unique within an invocation";
export const ERROR_TOO_FEW_OPTIONS = `Error: Each question requires at least ${MIN_OPTIONS} options`;
export const ERROR_RESERVED_LABEL = `Error: Option label is reserved (${RESERVED_LABELS.join(", ")})`;
export const ERROR_DUPLICATE_OPTION_LABEL = "Error: Option labels must be unique within a question";

// ---------------------------------------------------------------------------
// Normalization
// ---------------------------------------------------------------------------

/**
 * Normalize line terminators in model-supplied text: a CRLF becomes LF and a
 * lone CR is deleted, because a bare CR is a cursor-control byte rather than
 * text and would overwrite the row it lands in.
 */
export function normalizeLineTerminators(text) {
  return String(text).replace(/\r\n/g, "\n").replace(/\r/g, "");
}

function normalizeStringFields(object, keys) {
  const out = { ...object };
  for (const key of keys) {
    if (typeof object[key] === "string") out[key] = normalizeLineTerminators(object[key]);
  }
  return out;
}

/**
 * Return a copy of the parameters with every user-facing string normalized.
 * Runs before validation so the reserved-label and duplicate-label guards
 * compare the text the user actually sees.
 */
export function normalizeQuestionParams(params) {
  const source = params && typeof params === "object" ? params : {};
  const questions = Array.isArray(source.questions) ? source.questions : [];
  return {
    ...source,
    questions: questions.map((question) => {
      const fields = question && typeof question === "object" ? question : {};
      const options = Array.isArray(fields.options) ? fields.options : [];
      return {
        ...normalizeStringFields(fields, ["question", "header"]),
        options: options.map((option) =>
          normalizeStringFields(option && typeof option === "object" ? option : {}, ["label", "description", "preview"]),
        ),
      };
    }),
  };
}

// ---------------------------------------------------------------------------
// Validation
// ---------------------------------------------------------------------------

/**
 * Validate the parameters. `reserved_label` short-circuits before
 * `duplicate_option_label`, matching the reference implementation.
 */
export function validateQuestionnaire(typed) {
  const questions = Array.isArray(typed && typed.questions) ? typed.questions : [];
  if (questions.length === 0) {
    return { ok: false, error: "no_questions", message: ERROR_NO_QUESTIONS };
  }
  if (questions.length > MAX_QUESTIONS) {
    return { ok: false, error: "too_many_questions", message: ERROR_TOO_MANY_QUESTIONS };
  }

  const seenQuestions = new Set();
  for (const question of questions) {
    const text = typeof question.question === "string" ? question.question : "";
    if (seenQuestions.has(text)) {
      return { ok: false, error: "duplicate_question", message: ERROR_DUPLICATE_QUESTION };
    }
    seenQuestions.add(text);
  }

  for (const question of questions) {
    const options = Array.isArray(question.options) ? question.options : [];
    if (options.length < MIN_OPTIONS) {
      return { ok: false, error: "empty_options", message: ERROR_TOO_FEW_OPTIONS };
    }
    const seenLabels = new Set();
    for (const option of options) {
      const label = typeof option.label === "string" ? option.label : "";
      if (RESERVED_LABEL_SET.has(label)) {
        return { ok: false, error: "reserved_label", message: ERROR_RESERVED_LABEL };
      }
      if (seenLabels.has(label)) {
        return { ok: false, error: "duplicate_option_label", message: ERROR_DUPLICATE_OPTION_LABEL };
      }
      seenLabels.add(label);
    }
  }
  return { ok: true };
}

// ---------------------------------------------------------------------------
// Answers and the model-facing envelope
// ---------------------------------------------------------------------------

/** Render an answer's scalar form; empty answers fall back to `(no input)`. */
export function formatAnswerScalar(answer) {
  switch (answer.kind) {
    case "multi": {
      const values = [...(answer.selected || [])];
      if (answer.answer && answer.answer.length > 0) values.push(answer.answer);
      return values.length > 0 ? values.join(", ") : NO_INPUT_PLACEHOLDER;
    }
    case "custom":
      return answer.answer && answer.answer.length > 0 ? answer.answer : NO_INPUT_PLACEHOLDER;
    default:
      return answer.answer === null || answer.answer === undefined ? NO_INPUT_PLACEHOLDER : answer.answer;
  }
}

export function buildUnansweredSegment(indexes, params) {
  const names = indexes.map((index) => `"${params.questions[index] && params.questions[index].question}"`);
  return `unanswered: ${names.join(", ")}.`;
}

export function buildAnswerSegment(answer) {
  const parts = [`"${answer.question}"="${formatAnswerScalar(answer)}"`];
  if (answer.preview && answer.preview.length > 0) parts.push(`selected preview: ${answer.preview}`);
  if (answer.notes && answer.notes.length > 0) parts.push(`user notes: ${answer.notes}`);
  return `${parts.join(". ")}.`;
}

export function buildToolResult(text, details) {
  return { content: [{ type: "text", text }], details };
}

/**
 * Map a questionnaire result to the model-facing envelope. Cancelled and empty
 * results both collapse to the single decline string so the model sees one
 * canonical "didn't answer" signal.
 */
export function buildQuestionnaireResponse(result, params) {
  if (!result || result.cancelled) {
    const details = { answers: (result && result.answers) || [], cancelled: true };
    if (result && result.globalNote && result.globalNote.length > 0) details.globalNote = result.globalNote;
    return buildToolResult(DECLINE_MESSAGE, details);
  }
  const segments = [];
  const unanswered = [];
  for (let index = 0; index < params.questions.length; index++) {
    const answer = result.answers.find((entry) => entry.questionIndex === index);
    if (answer) segments.push(buildAnswerSegment(answer));
    else unanswered.push(index);
  }
  const hasGlobalNote = result.globalNote !== undefined && result.globalNote.length > 0;
  if (segments.length === 0 && !hasGlobalNote) {
    return buildToolResult(DECLINE_MESSAGE, { answers: result.answers, cancelled: true });
  }
  if (unanswered.length > 0) segments.push(buildUnansweredSegment(unanswered, params));
  if (hasGlobalNote) segments.push(`global note: ${result.globalNote}.`);
  const details = unanswered.length > 0 ? { ...result, unanswered } : result;
  return buildToolResult(`${ENVELOPE_PREFIX} ${segments.join(" ")} ${ENVELOPE_SUFFIX}`, details);
}

export function isQuestionnaireResult(value) {
  if (!value || typeof value !== "object") return false;
  return Array.isArray(value.answers) && typeof value.cancelled === "boolean";
}

/** The questions a recorded tool call carried, for the transcript receipt. */
export function recordedQuestions(args) {
  const questions = Array.isArray(args && args.questions) ? args.questions : [];
  return questions.map((question) => {
    const fields = question && typeof question === "object" ? question : {};
    return {
      header: typeof fields.header === "string" ? fields.header : "",
      question: typeof fields.question === "string" ? fields.question : undefined,
    };
  });
}

// ---------------------------------------------------------------------------
// Transcript receipt
// ---------------------------------------------------------------------------

const RECOMMENDED_SUFFIX = /\s*\(Recommended\)$/;

function answerText(answer) {
  if (!answer) return "not answered";
  const typed = answer.answer ? `"${answer.answer}"` : undefined;
  const picks =
    answer.kind === "option"
      ? [label(answer.answer || "")]
      : answer.kind === "custom"
        ? [typed]
        : [...(answer.selected || []).map(label), typed];
  const shown = picks.filter(Boolean).join(", ");
  return shown.length > 0 ? shown : NO_INPUT_PLACEHOLDER;
}

function label(text) {
  return text.replace(RECOMMENDED_SUFFIX, "");
}

/** The transcript receipt's heading line. */
function receiptTitle(details, questions) {
  if (!details) return ui().fg("success", "✓");
  if (details.cancelled) return ui().fg("dim", "✗ no answer");
  if (questions.length > 1) return ui().fg("success", "✓");
  const answer = details.answers[0];
  return ui().fg("success", "✓ " + answerText(answer));
}

/** The transcript receipt's body lines. */
function receiptBody(details, questions) {
  if (!details || details.cancelled) return [];
  if (questions.length > 1) return tableLines(details, questions);
  const lines = [];
  if (questions[0] && questions[0].question) lines.push(ui().fg("dim", questions[0].question));
  const answer = details.answers[0];
  if (answer && answer.notes) lines.push(ui().fg("dim", "✎ " + answer.notes));
  if (details.globalNote) lines.push(ui().fg("dim", "✎ " + details.globalNote));
  return lines;
}

function tableLines(details, questions) {
  const headerWidth = Math.max(...questions.map((question) => ui().width(question.header)));
  const lines = [];
  questions.forEach((question, index) => {
    const answer = details.answers.find((entry) => entry.questionIndex === index);
    const header = ui().pad(question.header, headerWidth);
    lines.push(ui().fg("muted", header) + "  " + answerText(answer));
  });
  if (details.globalNote) lines.push(ui().fg("dim", "✎ " + details.globalNote));
  return lines;
}

function firstTextLine(result) {
  const content = result && Array.isArray(result.content) ? result.content : [];
  const block = content.find((entry) => entry && entry.type === "text");
  const text = block && typeof block.text === "string" ? block.text : "";
  return text.split("\n")[0] || "";
}

// ---------------------------------------------------------------------------
// Dialog
// ---------------------------------------------------------------------------

const HINT_PARTS = {
  enter: "Enter to select",
  nav: "↑/↓ to navigate",
  toggle: "Space to toggle",
  tab: "Tab to switch questions",
  cancel: "Esc to cancel",
  newline: "Shift+Enter for newline",
  clear: "Ctrl+U to clear",
  // Filled from ezpi.json extensions.config (see applyDialogConfig).
  notes: "n to add notes",
  collapse: "ctrl+] to collapse",
  expand: "ctrl+] to expand",
};

const REVIEW_HEADING = "Review your answers";
const READY_PROMPT = "Ready to submit your answers?";
const INCOMPLETE_WARNING = "⚠ Answer remaining questions before submitting:";
const SUBMIT_LABEL = "Submit";

// Both keys are configurable; an empty collapseKey disables collapsing.
let collapseKey = "ctrl+]";
let notesKey = "n";

/** Normalize a key spec ("Ctrl+]", "ctrl+shift+n") to the host's spelling. */
function normalizeKeySpec(spec) {
  return String(spec)
    .trim()
    .toLowerCase()
    .split("+")
    .map((part) => part.trim())
    .filter((part) => part.length > 0)
    .join("+");
}

/** Render a key spec for hint text ("ctrl+]" → "Ctrl+]", "f9" → "F9"). */
function displayKeySpec(spec) {
  return spec
    .split("+")
    .map((part) => (part.length <= 1 ? part.toUpperCase() : part.charAt(0).toUpperCase() + part.slice(1)))
    .join("+");
}

/** A single-character notes key reads better as typed ("n", not "N"). */
function displayNotesKey(spec) {
  return Array.from(spec).length === 1 ? spec : displayKeySpec(spec);
}

applyDialogConfig({});

/** Read the per-extension settings from ezpi.json extensions.config. */
function applyDialogConfig(config) {
  const settings = config && typeof config === "object" ? config : {};
  const collapse = settings.collapseKey;
  if (typeof collapse === "string") {
    collapseKey = collapse.trim() === "off" ? "" : normalizeKeySpec(collapse);
  }
  const notes = settings.notesKey;
  if (typeof notes === "string" && notes.trim() !== "") notesKey = normalizeKeySpec(notes);
  HINT_PARTS.notes = displayNotesKey(notesKey) + " to add notes";
  HINT_PARTS.collapse = collapseKey === "" ? "" : displayKeySpec(collapseKey) + " to collapse";
  HINT_PARTS.expand = collapseKey === "" ? "" : displayKeySpec(collapseKey) + " to expand";
}

/**
 * Run the questionnaire dialog. Resolves to `{answers, cancelled, globalNote}`;
 * Esc yields `cancelled: true` while keeping every note already written.
 */
async function runDialog(params) {
  const questions = params.questions;
  const submitTab = questions.length; // the Submit tab's index
  const state = {
    tab: 0,
    focus: questions.map(() => 0),
    drafts: questions.map(() => ""),
    inputMode: questions.map(() => false),
    answers: questions.map(() => null),
    notes: questions.map(() => ""),
    globalNote: "",
    notesMode: false,
    notesTarget: 0,
    notesDraft: "",
    collapsed: false,
    scroll: questions.map(() => 0),
    warning: "",
    count: questions.length,
  };

  const component = {
    title: "Ask",
    attention: true,
    render: (width, height) => renderDialog(state, questions, width, height),
    onKey: (key) => handleKey(state, questions, key),
    onPaste: (text) => {
      if (state.notesMode) {
        state.notesDraft += text;
        return "consume";
      }
      if (state.inputMode[state.tab]) {
        state.drafts[state.tab] += text;
        return "consume";
      }
      return "ignore";
    },
  };

  const result = await ui().custom(component);
  if (!result || result.cancelled) {
    const answers = collectAnswers(state, questions);
    const cancelled = { answers, cancelled: true };
    if (state.globalNote.length > 0) cancelled.globalNote = state.globalNote;
    return cancelled;
  }
  return result;
}

/** Build the result object for a completed questionnaire. */
function collectAnswers(state, questions) {
  const answers = [];
  questions.forEach((question, index) => {
    const answer = state.answers[index];
    if (!answer) return;
    const entry = {
      questionIndex: index,
      question: question.question,
      kind: answer.kind,
      answer: answer.answer === undefined ? null : answer.answer,
    };
    if (answer.kind === "multi") entry.selected = answer.selected || [];
    const note = state.notes[index];
    if (note && note.length > 0) entry.notes = note;
    if (answer.preview && answer.preview.length > 0) entry.preview = answer.preview;
    answers.push(entry);
  });
  return answers;
}

/** Close the dialog with the current answers. */
function closeWith(state, questions, cancelled) {
  const answers = collectAnswers(state, questions);
  const result = { answers, cancelled: cancelled === true };
  if (state.globalNote.length > 0) result.globalNote = state.globalNote;
  return { status: "close", result };
}

/** Rows of one question tab: its options, "Type something.", and "Next". */
function rowsOf(question) {
  const rows = question.options.map((option) => ({ kind: "option", option }));
  rows.push({ kind: "custom", label: LABEL_TYPE_SOMETHING });
  if (question.multiSelect) rows.push({ kind: "next", label: LABEL_NEXT });
  return rows;
}

function isAnswered(state, index) {
  const answer = state.answers[index];
  if (!answer) return false;
  if (answer.kind === "multi") {
    return (answer.selected && answer.selected.length > 0) || (answer.answer && answer.answer.length > 0);
  }
  return true;
}

function unansweredIndexes(state, questions) {
  const out = [];
  questions.forEach((question, index) => {
    if (!isAnswered(state, index)) out.push(index);
  });
  return out;
}

/** Commit the focused option of a single-select question and advance. */
function selectOption(state, questions, index, option) {
  state.answers[index] = {
    kind: "option",
    answer: option.label,
    preview: typeof option.preview === "string" && option.preview.length > 0 ? option.preview : undefined,
  };
  state.drafts[index] = "";
  advance(state, questions);
}

/** Toggle one option of a multi-select question. */
function toggleOption(state, questions, index, option) {
  const current = state.answers[index];
  const selected = current && current.kind === "multi" ? [...(current.selected || [])] : [];
  const position = selected.indexOf(option.label);
  if (position >= 0) selected.splice(position, 1);
  else selected.push(option.label);
  storeMulti(state, index, selected);
}

/** Keep the multi-select answer in sync with the selected labels and draft. */
function storeMulti(state, index, selected) {
  const draft = state.drafts[index];
  state.answers[index] = {
    kind: "multi",
    selected: [...selected],
    answer: draft.length > 0 ? draft : null,
  };
}

/** Move to the next tab, or to Submit when this was the last question. */
function advance(state, questions) {
  state.tab = state.tab + 1;
  if (state.tab > questions.length) state.tab = questions.length;
}

function handleKey(state, questions, key) {
  if (state.collapsed) {
    if (collapseKey !== "" && key === collapseKey) {
      state.collapsed = false;
      return "consume";
    }
    if (key === "esc" || key === "ctrl+c") return closeWith(state, questions, true);
    return "consume";
  }
  if (state.notesMode) {
    handleNotesKey(state, key);
    return "consume";
  }
  if (state.tab < questions.length && state.inputMode[state.tab]) {
    return handleInputKey(state, questions, key);
  }

  const question = questions[state.tab];
  const rows = question ? rowsOf(question) : [];

  if (collapseKey !== "" && key === collapseKey) {
    state.collapsed = true;
    return "consume";
  }
  switch (key) {
    case "esc":
    case "ctrl+c":
      return closeWith(state, questions, true);
    case "up":
      moveFocus(state, questions, -1);
      return "consume";
    case "down":
      moveFocus(state, questions, 1);
      return "consume";
    case "shift+tab":
      switchTab(state, questions, -1);
      return "consume";
    case "tab":
      switchTab(state, questions, 1);
      return "consume";
    case "left":
      switchTab(state, questions, -1);
      return "consume";
    case "right":
      switchTab(state, questions, 1);
      return "consume";
    case notesKey:
      openNotes(state, questions);
      return "consume";
    case "space":
      return handleSpace(state, questions, rows);
    case "enter":
      return handleEnter(state, questions, rows);
  }

  if (key.length === 1 && key >= "1" && key <= "9") {
    const index = Number(key) - 1;
    if (index < rows.length && rows[index].kind !== "next") {
      state.focus[state.tab] = index;
      return handleEnter(state, questions, rows);
    }
  }
  return "ignore";
}

function moveFocus(state, questions, delta) {
  const question = questions[state.tab];
  if (!question) return;
  const count = rowsOf(question).length;
  const current = state.focus[state.tab];
  state.focus[state.tab] = (current + delta + count) % count;
}

function switchTab(state, questions, delta) {
  const count = questions.length + 1; // question tabs plus Submit
  state.tab = (state.tab + delta + count) % count;
}

function handleSpace(state, questions, rows) {
  if (state.tab >= questions.length) return "consume";
  const question = questions[state.tab];
  const row = rows[state.focus[state.tab]];
  if (!row) return "consume";
  if (row.kind === "option" && question.multiSelect) {
    toggleOption(state, questions, state.tab, row.option);
    return "consume";
  }
  if (row.kind === "custom") {
    state.inputMode[state.tab] = true;
    state.drafts[state.tab] += " ";
    return "consume";
  }
  return "ignore";
}

function handleEnter(state, questions, rows) {
  if (state.tab >= questions.length) return handleSubmit(state, questions);
  const index = state.tab;
  const question = questions[index];
  const row = rows[state.focus[index]];
  if (!row) return "consume";
  switch (row.kind) {
    case "option":
      if (question.multiSelect) {
        toggleOption(state, questions, index, row.option);
        return "consume";
      }
      selectOption(state, questions, index, row.option);
      return "consume";
    case "custom":
      state.inputMode[index] = true;
      return "consume";
    case "next":
      advance(state, questions);
      return "consume";
  }
  return "consume";
}

function handleSubmit(state, questions) {
  const missing = unansweredIndexes(state, questions);
  if (missing.length > 0 && state.warning === "") {
    state.warning = INCOMPLETE_WARNING + " " + missing.map((index) => questions[index].question).join(", ");
    return "consume";
  }
  return closeWith(state, questions, false);
}

function handleInputKey(state, questions, key) {
  const index = state.tab;
  const question = questions[index];
  if (key === "enter") {
    const draft = state.drafts[index];
    if (question.multiSelect) {
      // The draft becomes part of the multi answer; focus Next so Enter
      // commits the question.
      state.inputMode[index] = false;
      const rows = rowsOf(question);
      state.focus[index] = rows.length - 1;
      return "consume";
    }
    if (draft.trim().length === 0) return "consume";
    state.answers[index] = { kind: "custom", answer: draft };
    state.inputMode[index] = false;
    advance(state, questions);
    return "consume";
  }
  if (key === "esc" || key === "ctrl+c") return closeWith(state, questions, true);
  if (key === "backspace") {
    const chars = Array.from(state.drafts[index]);
    chars.pop();
    state.drafts[index] = chars.join("");
    return "consume";
  }
  if (key === "shift+enter" || key === "alt+enter") {
    state.drafts[index] += "\n";
    return "consume";
  }
  if (key === "ctrl+u") {
    state.drafts[index] = "";
    return "consume";
  }
  if (key === "space") {
    state.drafts[index] += " ";
    return "consume";
  }
  if (key === "up" || key === "down") {
    state.inputMode[index] = false;
    const rows = rowsOf(question);
    const current = state.focus[index];
    const next = key === "up" ? (current - 1 + rows.length) % rows.length : (current + 1) % rows.length;
    state.focus[index] = next;
    return "consume";
  }
  if (key.length === 1) {
    state.drafts[index] += key;
    return "consume";
  }
  return "ignore";
}

function openNotes(state, questions) {
  state.notesMode = true;
  state.notesTarget = state.tab;
  state.notesDraft = state.tab >= questions.length ? state.globalNote : state.notes[state.tab] || "";
}

function handleNotesKey(state, key) {
  if (key === "esc" || key === "enter") {
    if (state.notesTarget >= state.count) state.globalNote = state.notesDraft;
    else state.notes[state.notesTarget] = state.notesDraft;
    state.notesMode = false;
    return;
  }
  if (key === "backspace") {
    const chars = Array.from(state.notesDraft);
    chars.pop();
    state.notesDraft = chars.join("");
    return;
  }
  if (key === "shift+enter" || key === "alt+enter") {
    state.notesDraft += "\n";
    return;
  }
  if (key === "space") {
    state.notesDraft += " ";
    return;
  }
  if (key.length === 1) state.notesDraft += key;
}

// ---------------------------------------------------------------------------
// Layout
// ---------------------------------------------------------------------------

/** Render the whole dialog at one terminal size. */
function renderDialog(state, questions, width, height) {
  if (state.collapsed) {
    const count = questions.length === 1 ? "1 question" : questions.length + " questions";
    const line =
      ui().fg("dim", "▸ Ask · ") +
      ui().fg("muted", count) +
      ui().fg("dim", " (" + HINT_PARTS.expand + " · " + HINT_PARTS.cancel + ")");
    return [ui().truncate(line, width)];
  }

  const budget = Math.max(4, Math.min(height, Math.max(12, Math.floor(height * 0.7))));
  const lines = [];

  const tabs = renderTabs(state, questions, width);
  if (tabs) lines.push(tabs);

  if (state.tab >= questions.length) {
    renderSubmitTab(state, questions, width, lines);
    return clipTo(lines, budget, width);
  }

  const question = questions[state.tab];
  const rows = rowsOf(question);
  const previewOption = previewOptionOf(state, question, rows);
  const sideBySide = previewOption !== null && width >= 100;
  const previewCols = sideBySide ? previewWidth(width) : 0;
  const leftWidth = sideBySide ? Math.max(30, width - previewCols - 2) : width;

  for (const line of ui().wrap(question.question, leftWidth)) {
    lines.push(ui().fg("text", line));
  }
  if (state.notes[state.tab]) {
    lines.push(ui().fg("dim", "Note for this answer: " + firstLine(state.notes[state.tab])));
  }
  const hint = renderHint(state, question);
  const available = Math.max(1, budget - lines.length - 2);

  if (sideBySide) {
    const optionLines = renderRows(state, question, rows, leftWidth, available);
    const box = previewBox(previewOption, previewCols, Math.max(available, 6));
    const count = Math.max(optionLines.length, box.length);
    for (let i = 0; i < count; i++) {
      lines.push(padTo(optionLines[i] || "", leftWidth) + "  " + (box[i] || ""));
    }
  } else {
    lines.push(...renderRows(state, question, rows, leftWidth, available));
    if (previewOption) {
      lines.push(...previewBox(previewOption, Math.max(20, width - 2), Math.min(8, Math.max(3, budget - lines.length - 2))));
    }
  }

  lines.push(ui().fg("dim", ui().truncate(hint, width)));
  if (state.warning) lines.push(ui().fg("warning", ui().truncate(state.warning, width)));
  return clipTo(lines, budget, width);
}

/** Cut a rendered block to its budget, keeping the hint lines at the end. */
function clipTo(lines, budget, width) {
  if (lines.length <= budget) return lines.map((line) => ui().truncate(line, width));
  const head = Math.max(1, budget - 2);
  const out = lines.slice(0, head);
  out.push(ui().fg("dim", "↓ " + (lines.length - budget + 1) + " more lines"));
  out.push(lines[lines.length - 1]);
  return out.map((line) => ui().truncate(line, width));
}

function renderTabs(state, questions, width) {
  if (questions.length <= 1) return "";
  const parts = [];
  questions.forEach((question, index) => {
    const text = question.header || "Q" + (index + 1);
    parts.push(index === state.tab ? ui().fg("accent", ui().bold("[" + text + "]")) : ui().fg("muted", text));
  });
  const active = state.tab === questions.length;
  parts.push(active ? ui().fg("accent", ui().bold("[" + SUBMIT_LABEL + "]")) : ui().fg("muted", SUBMIT_LABEL));
  return ui().truncate(parts.join("  "), width);
}

function renderRows(state, question, rows, width, available) {
  const lines = [];
  const focus = state.focus[state.tab];
  const multi = question.multiSelect === true;
  const height = Math.max(1, available);

  let scroll = state.scroll[state.tab];
  if (focus < scroll) scroll = focus;
  if (focus >= scroll + height) scroll = focus - height + 1;
  state.scroll[state.tab] = scroll;

  for (let i = scroll; i < Math.min(rows.length, scroll + height); i++) {
    const row = rows[i];
    const focused = i === focus;
    const marker = focused ? ui().fg("accent", "❯ ") : "  ";
    let body = "";
    if (row.kind === "option") {
      const checked = multi && isChecked(state, question, row.option.label);
      const box = multi ? (checked ? "[✔] " : "[ ] ") : "";
      body = ui().fg(focused ? "accent" : "text", box + row.option.label);
    } else if (row.kind === "custom") {
      const draft = state.drafts[state.tab];
      if (state.inputMode[state.tab]) {
        body = ui().fg("text", draft) + ui().fg("accent", "▏");
      } else if (draft.length > 0) {
        body = ui().fg("muted", draft);
      } else {
        body = ui().fg(focused ? "accent" : "muted", LABEL_TYPE_SOMETHING);
      }
    } else {
      body = ui().fg(focused ? "accent" : "muted", LABEL_NEXT);
    }
    lines.push(marker + ui().truncate(body, Math.max(1, width - 2)));
  }
  if (rows.length > height) {
    const from = scroll + 1;
    const to = Math.min(rows.length, scroll + height);
    lines.push(ui().fg("dim", "  ↕ " + from + "-" + to + " of " + rows.length));
  }
  return lines;
}

function renderSubmitTab(state, questions, width, lines) {
  lines.push(ui().fg("text", ui().bold(REVIEW_HEADING)));
  const headerWidth = Math.max(...questions.map((question) => ui().width(question.header || "")));
  questions.forEach((question, index) => {
    const answer = state.answers[index];
    const header = ui().pad(ui().fg("muted", question.header || "Q" + (index + 1)), headerWidth);
    const text = answer ? answerSummary(answer) : ui().fg("dim", "not answered");
    lines.push("  " + header + "  " + ui().truncate(text, Math.max(1, width - headerWidth - 4)));
  });
  if (state.globalNote) lines.push("  " + ui().fg("dim", "✎ " + firstLine(state.globalNote)));
  lines.push("");
  if (state.warning === "") lines.push(ui().fg("dim", READY_PROMPT));
  lines.push(ui().fg("accent", "❯ " + SUBMIT_LABEL));
  if (state.warning) lines.push(ui().fg("warning", ui().truncate(state.warning, width)));
  const hint = [HINT_PARTS.enter, HINT_PARTS.notes, HINT_PARTS.cancel, HINT_PARTS.collapse].join(" · ");
  lines.push(ui().fg("dim", ui().truncate(hint, width)));
}

function answerSummary(answer) {
  if (answer.kind === "multi") {
    const picks = (answer.selected || []).map(label);
    if (answer.answer) picks.push('"' + answer.answer + '"');
    return picks.length > 0 ? picks.join(", ") : NO_INPUT_PLACEHOLDER;
  }
  if (answer.kind === "custom") return '"' + (answer.answer || "") + '"';
  return answer.answer || NO_INPUT_PLACEHOLDER;
}

function isChecked(state, question, optionLabel) {
  const answer = state.answers[state.tab];
  return Boolean(answer && answer.kind === "multi" && (answer.selected || []).includes(optionLabel));
}

function renderHint(state, question) {
  const parts = [HINT_PARTS.enter, HINT_PARTS.nav];
  if (question.multiSelect) parts.push(HINT_PARTS.toggle);
  if (state.inputMode[state.tab]) parts.push(HINT_PARTS.newline, HINT_PARTS.clear);
  else parts.push(HINT_PARTS.notes);
  if (state.count > 1) parts.push(HINT_PARTS.tab);
  parts.push(HINT_PARTS.cancel, HINT_PARTS.collapse);
  return parts.join(" · ");
}

function previewOptionOf(state, question, rows) {
  if (question.multiSelect) return null;
  const row = rows[state.focus[state.tab]];
  if (!row || row.kind !== "option") return null;
  const preview = row.option.preview;
  return typeof preview === "string" && preview.length > 0 ? row.option : null;
}

function previewWidth(width) {
  return Math.max(30, Math.floor(width * 0.42));
}

/** Draw a bordered, internally clipped preview box. */
function previewBox(option, width, height) {
  const inner = Math.max(10, width - 4);
  const body = ui().markdown(option.preview || "", inner);
  const label = " preview ";
  const topFill = Math.max(0, width - label.length - 2);
  const lines = [ui().fg("borderMuted", "┌" + label + "─".repeat(topFill) + "┐")];
  const rows = Math.max(1, height - 2);
  for (let i = 0; i < rows; i++) {
    const text = i < body.length ? body[i] : "";
    const padded = ui().pad(ui().truncate(text, inner), inner);
    lines.push(ui().fg("borderMuted", "│ ") + padded + ui().fg("borderMuted", " │"));
  }
  lines.push(ui().fg("borderMuted", "└" + "─".repeat(Math.max(0, width - 2)) + "┘"));
  return lines;
}

function padTo(text, width) {
  return ui().pad(text, width);
}

function firstLine(text) {
  const index = text.indexOf("\n");
  return index < 0 ? text : text.slice(0, index);
}

