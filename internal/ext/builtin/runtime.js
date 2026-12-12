// runtime.js — the `pi` facade every extension receives.
//
// This file is evaluated in global scope before any extension loads, so the
// host functions prefixed with `__ezpi` are already registered. Everything here
// is generic: the host knows nothing about any particular extension, and an
// extension only sees the API documented in README.md §7.2.
(function () {
  "use strict";

  const API = 1;

  /** Tool implementations by registration index (the host stores only the index). */
  const toolImpls = [];
  /** Extension states by id: event handlers and the config the host supplied. */
  const extensionStates = new Map();
  /** Live `pi.ui.custom` components by host id. */
  const components = new Map();

  let loading = null;

  function parse(json, fallback) {
    if (typeof json !== "string" || json === "") return fallback;
    try {
      return JSON.parse(json);
    } catch (_) {
      return fallback;
    }
  }

  function str(value) {
    if (typeof value === "string") return value;
    if (value === null || value === undefined) return "";
    return String(value);
  }

  function linesOf(value) {
    return Array.isArray(value) ? value.map(str) : [];
  }

  function currentState() {
    if (!loading) throw new Error("pi is only usable while an extension loads");
    return loading;
  }

  function makeToolResult(value) {
    const out = { text: "", isError: false };
    if (value === null || value === undefined) return out;
    if (typeof value === "string") {
      out.text = value;
      return out;
    }
    if (typeof value !== "object") {
      out.text = str(value);
      return out;
    }
    if (typeof value.text === "string") {
      out.text = value.text;
    } else if (Array.isArray(value.content)) {
      out.text = value.content
        .map((block) => (block && typeof block.text === "string" ? block.text : ""))
        .join("");
    }
    out.isError = value.isError === true;
    if (value.details !== undefined) out.details = value.details;
    if (value.display && typeof value.display === "object") {
      out.display = { title: str(value.display.title), lines: linesOf(value.display.lines) };
    }
    return out;
  }

  function toolContext() {
    const context = parse(__ezpiContext(), {});
    const size = parse(__ezpiSize(), { width: 80, height: 24 });
    return {
      cwd: context.cwd || "",
      agentDir: context.agentDir || "",
      session: context.session || "",
      mode: context.mode || "tui",
      hasUI: context.hasUI === true,
      width: size.width | 0,
      height: size.height | 0,
    };
  }

  function textHelpers() {
    return {
      width: (s) => __ezpiWidth(str(s)),
      truncate: (s, w) => __ezpiTruncate(str(s), w | 0),
      wrap: (s, w) => parse(__ezpiWrap(str(s), w | 0), []),
      pad: (s, w) => __ezpiPad(str(s), w | 0),
      markdown: (s, w) => parse(__ezpiMarkdown(str(s), w | 0), []),
      fg: (role, s) => __ezpiStyle(str(role), str(s)),
      bold: (s) => __ezpiBold(str(s)),
      size: () => parse(__ezpiSize(), { width: 80, height: 24 }),
      notify: (text) => {
        __ezpiNotify(str(text));
      },
    };
  }

  /**
   * A key result is `{status, result}`. A bare "close" resolves with the last
   * `this.result` the handler set, so a component can build its answer while
   * the user moves around and close on the confirming key.
   */
  function keyOutcome(spec, value) {
    if (value === "close") {
      return { status: "close", result: spec.result === undefined ? null : spec.result };
    }
    if (value === "ignore" || value === "consume") return { status: value };
    if (value && typeof value === "object") {
      const status = value.status === "close" || value.status === "ignore" ? value.status : "consume";
      const result = "result" in value ? value.result : spec.result;
      return status === "close" ? { status: status, result: result === undefined ? null : result } : { status: status };
    }
    return { status: "consume" };
  }

  function guarded(fn, fallback) {
    return function () {
      try {
        return fn.apply(this, arguments);
      } catch (error) {
        return typeof fallback === "function" ? fallback(error) : fallback;
      }
    };
  }

  function componentSpecs() {
    const helpers = textHelpers();
    return {
      /** Show one generic component and resolve with its result. */
      custom(spec) {
        if (!spec || typeof spec !== "object") throw new Error("pi.ui.custom needs a component spec");
        if (typeof spec.render !== "function") throw new Error("pi.ui.custom needs a render function");
        // The host resolves this promise when the UI closes the component; the
        // value is the one the last key handler reported.
        return __ezpiCustom(spec);
      },
      /** Pick one value from a list of strings (or {label, value} entries). */
      async select(options, opts) {
        const config = opts || {};
        const entries = (Array.isArray(options) ? options : []).map((entry) =>
          typeof entry === "string" ? { label: entry, value: entry } : { label: str(entry.label), value: entry.value },
        );
        if (entries.length === 0) return undefined;
        let index = 0;
        let scroll = 0;
        const title = str(config.title || "Select");
        const result = await helpers.custom({
          title,
          render(width, height) {
            const visible = Math.max(1, height - 2);
            if (index < scroll) scroll = index;
            if (index >= scroll + visible) scroll = index - visible + 1;
            const out = [];
            for (let i = scroll; i < Math.min(entries.length, scroll + visible); i++) {
              const marker = i === index ? "❯ " : "  ";
              out.push(marker + entries[i].label);
            }
            return out;
          },
          onKey(key) {
            if (key === "up" || key === "ctrl+p") {
              index = (index - 1 + entries.length) % entries.length;
              return "consume";
            }
            if (key === "down" || key === "ctrl+n") {
              index = (index + 1) % entries.length;
              return "consume";
            }
            if (key === "enter" || key === "space") {
              this.result = entries[index].value;
              return "close";
            }
            if (key === "esc" || key === "ctrl+c") return { status: "close", result: null };
            return "ignore";
          },
        });
        return result === null || result === undefined ? undefined : result;
      },
      /** Read one line of text; `undefined` when cancelled. */
      async input(prompt, opts) {
        const config = opts || {};
        let draft = str(config.initial || "");
        const title = str(prompt || config.title || "Input");
        return helpers.custom({
          title,
          render() {
            return ["❯ " + draft];
          },
          onKey(key) {
            if (key === "enter") {
              this.result = draft;
              return "close";
            }
            if (key === "esc" || key === "ctrl+c") return { status: "close", result: null };
            if (key === "backspace") {
              draft = draft.slice(0, -1);
              return "consume";
            }
            if (key === "space") {
              draft += " ";
              return "consume";
            }
            if (key.length === 1) {
              draft += key;
              return "consume";
            }
            return "ignore";
          },
        });
      },
      /** Ask yes/no; resolves to a boolean, or undefined when cancelled. */
      async confirm(prompt, opts) {
        const config = opts || {};
        const yes = str(config.yes || "Yes");
        const no = str(config.no || "No");
        const value = await helpers.select([yes, no], { title: str(prompt || config.title || "Confirm") });
        if (value === undefined) return undefined;
        return value === yes;
      },
    };
  }

  function makePI(state) {
    const helpers = textHelpers();
    const ui = componentSpecs();
    const context = toolContext();
    return {
      api: API,
      id: state.id,
      config: state.config,
      context: context,
      keys(action) {
        return parse(__ezpiKeys(str(action)), []);
      },
      key(action) {
        const keys = parse(__ezpiKeys(str(action)), []);
        return keys.length > 0 ? keys[0] : "";
      },
      log(message) {
        __ezpiLog("info", str(message));
      },
      warn(message) {
        __ezpiLog("warn", str(message));
      },
      error(message) {
        __ezpiLog("error", str(message));
      },
      on(event, handler) {
        if (typeof handler !== "function") throw new Error("pi.on needs a handler function");
        const name = str(event);
        if (!state.handlers.has(name)) state.handlers.set(name, []);
        state.handlers.get(name).push(handler);
      },
      registerTool(spec) {
        if (!spec || typeof spec !== "object") throw new Error("pi.registerTool needs a spec object");
        if (typeof spec.name !== "string" || spec.name.length === 0) {
          throw new Error("pi.registerTool needs a name");
        }
        if (!/^[A-Za-z0-9_-]{1,64}$/.test(spec.name)) {
          throw new Error("tool name must match [A-Za-z0-9_-]{1,64}: " + spec.name);
        }
        const index = toolImpls.length;
        toolImpls.push({ spec: spec, ext: state.id });
        __ezpiRegisterTool(
          JSON.stringify({
            name: spec.name,
            description: str(spec.description),
            parameters: spec.parameters && typeof spec.parameters === "object" ? spec.parameters : { type: "object" },
            snippet: str(spec.promptSnippet),
          }),
          index,
        );
        return { name: spec.name };
      },
      ui: {
        custom: ui.custom,
        select: ui.select,
        input: ui.input,
        confirm: ui.confirm,
        notify: ui.notify,
        size: helpers.size,
        width: helpers.width,
        truncate: helpers.truncate,
        wrap: helpers.wrap,
        pad: helpers.pad,
        markdown: helpers.markdown,
        fg: helpers.fg,
        bold: helpers.bold,
      },
    };
  }

  globalThis.__ezpiRuntime = {
    api: API,

    /** Import one extension module and run its default export with a facade. */
    async load(module, configJSON) {
      const id = str(module).startsWith("ezpi:ext/builtin/")
        ? str(module).slice("ezpi:ext/builtin/".length).replace(/\.js$/, "")
        : str(module).slice("ezpi:ext/".length).replace(/\.js$/, "");
      const state = {
        id: id,
        config: parse(configJSON, {}),
        handlers: new Map(),
      };
      extensionStates.set(id, state);
      const previous = loading;
      loading = state;
      try {
        const namespace = await import(module);
        const entry = namespace && namespace.default;
        if (typeof entry !== "function") {
          return undefined;
        }
        const outcome = await entry(makePI(state));
        return outcome === undefined ? null : outcome;
      } finally {
        loading = previous;
      }
    },
  };

  // The host drives these globals; they are not part of the extension API.

  globalThis.__ezpiInvoke = async function (index, argsJSON) {
    const impl = toolImpls[index];
    if (!impl) throw new Error("unknown extension tool index " + index);
    const args = parse(argsJSON, {});
    const context = toolContext();
    const value = await impl.spec.execute(args, context);
    return JSON.stringify(makeToolResult(value));
  };

  globalThis.__ezpiRenderTool = function (index, kind, payloadJSON, width, maxLines) {
    const impl = toolImpls[index];
    if (!impl) return JSON.stringify({ title: "", lines: [] });
    const render =
      kind === "call" ? impl.spec.renderCall : kind === "result" ? impl.spec.renderResult : null;
    if (typeof render !== "function") return JSON.stringify({ title: "", lines: [] });
    try {
      const payload = parse(payloadJSON, {});
      // renderCall receives the arguments; renderResult receives a result
      // shaped like the one the model saw, plus the tool arguments in options.
      const subject =
        kind === "result"
          ? {
              content: [{ type: "text", text: str(payload.text) }],
              details: payload.details,
            }
          : payload.args;
      const out = render(subject, {
        width: width | 0,
        maxLines: maxLines | 0,
        args: payload.args,
        isError: payload.isError === true,
        details: payload.details,
        text: payload.text,
      });
      if (out === null || out === undefined) return JSON.stringify({ title: "", lines: [] });
      if (typeof out === "string") return JSON.stringify({ title: "", lines: [out] });
      return JSON.stringify({ title: str(out.title), lines: linesOf(out.lines) });
    } catch (error) {
      return JSON.stringify({ title: "", lines: [], error: str(error && error.message ? error.message : error) });
    }
  };

  globalThis.__ezpiParseValue = function (json) {
    return parse(json, undefined);
  };

  globalThis.__ezpiComponentRegister = function (id, spec) {
    const render = typeof spec.render === "function" ? spec.render : () => [];
    const onKey = typeof spec.onKey === "function" ? spec.onKey : null;
    const onPaste = typeof spec.onPaste === "function" ? spec.onPaste : null;
    components.set(id, {
      spec: spec,
      value: undefined,
      render: guarded(render, () => []),
      onKey: onKey ? guarded(onKey, () => "ignore") : null,
      onPaste: onPaste ? guarded(onPaste, () => "ignore") : null,
    });
  };

  globalThis.__ezpiComponentRender = function (id, width, height) {
    const entry = components.get(id);
    if (!entry) return JSON.stringify({ lines: [], missing: true });
    try {
      const out = entry.render(width | 0, height | 0);
      return JSON.stringify({ lines: linesOf(out) });
    } catch (error) {
      return JSON.stringify({ lines: [], error: str(error && error.message ? error.message : error) });
    }
  };

  function applyOutcome(entry, outcome) {
    if (outcome.status === "close") entry.value = outcome.result;
    return { status: outcome.status };
  }

  globalThis.__ezpiComponentKey = function (id, key) {
    const entry = components.get(id);
    if (!entry || !entry.onKey) return JSON.stringify({ status: "ignore" });
    return JSON.stringify(applyOutcome(entry, keyOutcome(entry.spec, entry.onKey.call(entry.spec, key))));
  };

  globalThis.__ezpiComponentPaste = function (id, text) {
    const entry = components.get(id);
    if (!entry || !entry.onPaste) return JSON.stringify({ status: "ignore" });
    return JSON.stringify(applyOutcome(entry, keyOutcome(entry.spec, entry.onPaste.call(entry.spec, str(text)))));
  };

  /** The value a closed component resolves with, read before it is released. */
  globalThis.__ezpiComponentValue = function (id) {
    const entry = components.get(id);
    if (!entry) return "null";
    try {
      const encoded = JSON.stringify(entry.value);
      return encoded === undefined ? "null" : encoded;
    } catch (_) {
      return "null";
    }
  };

  globalThis.__ezpiComponentRelease = function (id) {
    components.delete(id);
  };

  globalThis.__ezpiEmit = function (event, payloadJSON) {
    const name = str(event);
    const payload = parse(payloadJSON, {});
    const out = { block: false, reason: "", errors: [] };
    for (const state of extensionStates.values()) {
      const handlers = state.handlers.get(name);
      if (!handlers) continue;
      for (const handler of handlers) {
        try {
          const value = handler(payload);
          if (value && typeof value === "object") {
            if (value.block === true) {
              out.block = true;
              out.reason = str(value.reason) || out.reason;
            }
            if (typeof value.text === "string") out.text = value.text;
            if (typeof value.isError === "boolean") out.isError = value.isError;
            if (typeof value.result === "string") out.result = value.result;
          }
        } catch (error) {
          out.errors.push(state.id + ": " + str(error && error.message ? error.message : error));
        }
      }
    }
    return JSON.stringify(out);
  };
})();
