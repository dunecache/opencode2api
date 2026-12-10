// Page: 上游提供商 — built-in OpenCode lanes and custom upstream providers.
import { api } from "../api.js";
import { loadProviders } from "../data.js";
import * as store from "../store.js";
import { t, onChange } from "../i18n.js";
import { $, $$, confirmDialog, copyText, el, emptyRow, formatNumber, openDialog, toast } from "../ui.js";

const OPENCODE_STYLES = ["opencode-v1", "opencode-v2"];
const COMPATIBLE_STYLES = ["openai", "anthropic"];
const AGENT_SHAPE = "opencode-agent-shape";

const filters = { query: "", kind: "all" };
let busy = false;

const providerList = (value = store.get("providers")) =>
  Array.isArray(value) ? value : value?.providers || [];

const badgeText = (origin) => {
  if (origin === "custom") return t("自定义", "providers.badge.custom");
  if (origin === "override") return t("覆盖", "providers.badge.override");
  return t("内置", "providers.badge.builtin");
};

const countText = (value) => t(`${value}`, "providers.count", value);

const isCustom = (provider) => provider.origin === "custom";

// The list holds one row per provider, so the table is wide; search and the
// kind chips narrow it to the upstream the operator is looking for.
const exposedModels = (provider) =>
  (provider.models || []).map((model) => (provider.model_prefix || "") + model);

const matches = (provider) => {
  if (filters.kind === "opencode" && provider.kind !== "opencode") return false;
  if (filters.kind === "openai-compatible" && provider.kind !== "openai-compatible") return false;
  if (filters.kind === "custom" && !isCustom(provider)) return false;
  if (!filters.query) return true;
  return [provider.id, provider.base_url || "", ...exposedModels(provider)]
    .join(" ")
    .toLowerCase()
    .includes(filters.query);
};

function setText(selector, value) {
  const node = $(selector);
  if (node) node.textContent = value;
}

function renderMetrics(list) {
  const custom = list.filter(isCustom).length;
  const models = list.reduce((total, provider) => total + (provider.models || []).length, 0);
  const keys = list.reduce((total, provider) => total + (provider.keys || []).length, 0);
  setText("#providers-metric-total", String(list.length));
  setText("#providers-metric-custom", String(custom));
  setText("#providers-metric-models", formatNumber(models));
  setText("#providers-metric-keys", String(keys));
}

function renderSummary(list, shown) {
  const custom = list.filter(isCustom).length;
  const builtin = list.length - custom;
  const base = t(
    `共 ${list.length} 个提供商 · 内置 ${builtin} · 自定义 ${custom}`,
    "providers.summary",
    list.length,
    builtin,
    custom,
  );
  setText(
    "#providers-summary",
    shown === list.length ? base : `${base} · ${t(`匹配 ${shown} 个`, "providers.summaryFiltered", shown)}`,
  );
}

function renderGroup(host, group, emptyMessage) {
  host.replaceChildren();
  if (!group.length) {
    emptyRow(host, 8, emptyMessage);
    return;
  }
  for (const provider of group) host.append(renderRow(provider));
}

function render(value) {
  const list = providerList(value);
  renderMetrics(list);
  const shown = list.filter(matches);
  renderGroup(
    $("#providers-rows-builtin"),
    shown.filter((provider) => !isCustom(provider)),
    list.filter((provider) => !isCustom(provider)).length
      ? t("没有匹配的内置通道", "providers.noMatchBuiltin")
      : t("暂无内置通道", "providers.noBuiltin"),
  );
  // A console without custom providers leads with an invitation instead of an
  // empty table; once one exists the table stays and only filters hide rows.
  const customBlock = $("#providers-custom-table");
  const emptyCard = $("#providers-custom-empty");
  const hasCustom = list.some(isCustom);
  customBlock?.classList.toggle("hidden", !hasCustom);
  emptyCard?.classList.toggle("hidden", hasCustom);
  renderGroup(
    $("#providers-rows-custom"),
    shown.filter(isCustom),
    t("没有匹配的自定义提供商", "providers.noMatchCustom"),
  );
  renderSummary(list, shown.length);
}

function renderRow(provider) {
  const actions = el("div", { class: "providers-actions" });
  const models = exposedModels(provider);
  if (models.length)
    actions.append(
      actionButton("providers.action.models", "查看模型", "btn-ghost", () => openModels(provider, models)),
    );
  if (provider.origin === "builtin") {
    actions.append(
      actionButton("providers.action.override", "覆盖", "btn-ghost", () =>
        openEditor(provider, "override"),
      ),
    );
  } else if (provider.origin === "override") {
    actions.append(
      actionButton("providers.action.edit", "编辑覆盖", "btn-ghost", () =>
        openEditor(provider, "edit"),
      ),
      actionButton("providers.action.reset", "恢复旧配置", "btn-ghost", (event) =>
        resetProvider(provider, event.currentTarget),
      ),
    );
  } else {
    actions.append(
      actionButton("providers.action.edit", "编辑", "btn-ghost", () =>
        openEditor(provider, "edit"),
      ),
      actionButton("providers.action.delete", "删除", "btn-danger", (event) =>
        deleteProvider(provider, event.currentTarget),
      ),
    );
  }

  const modelCount = models.length;
  const prefix = provider.model_prefix
    ? el("span", {
        class: "providers-hint",
        text: t(`前缀 ${provider.model_prefix}`, "providers.modelPrefixHint", provider.model_prefix),
      })
    : null;
  const modelList = el("span", {
    class: "providers-model-list mono",
    title: models.join("\n") || t("暂无模型", "providers.empty"),
    text: modelCount ? `${modelCount} · ${models.join(", ")}` : countText(0),
  });

  return el("tr", {}, [
    el("td", {}, [
      el("div", { class: "providers-provider" }, [
        el("span", { class: "providers-id", text: provider.id }),
        el("span", {
          class: `providers-badge ${provider.origin || "builtin"}`,
          text: badgeText(provider.origin),
        }),
        el("span", {
          class: `providers-badge kind-${provider.kind || "unknown"}`,
          text: kindText(provider.kind),
        }),
      ]),
    ]),
    el("td", { class: "providers-kind", text: provider.kind || "—" }),
    el("td", { class: "providers-style", text: provider.api_style || "—" }),
    el("td", {}, [
      el("span", {
        class: "providers-url mono",
        title: provider.base_url || "",
        text: provider.base_url || "—",
      }),
    ]),
    el("td", { class: "num", text: countText((provider.keys || []).length) }),
    el("td", {}, [
      el("div", { class: "providers-models" }, [modelList, prefix]),
    ]),
    el("td", { class: "providers-discovery", text: discoveryText(provider) }),
    el("td", {}, [actions]),
  ]);
}

function kindText(kind) {
  if (kind === "opencode") return t("OpenCode", "providers.kind.opencode");
  if (kind === "openai-compatible") return t("OpenAI 兼容", "providers.kind.compatible");
  return "—";
}

function actionButton(key, fallback, kind, onClick) {
  const button = el("button", {
    type: "button",
    class: `btn btn-sm ${kind}`,
    text: t(fallback, key),
  });
  button.addEventListener("click", onClick);
  return button;
}

// Discovery is the only automatic model source, so the column names it instead
// of repeating the mode the editor already stores.
function discoveryText(provider) {
  if (provider.kind !== "openai-compatible") return "—";
  const discovery = provider.discovery;
  if (!discovery || !discovery.mode || discovery.mode === "off")
    return t("手动列表", "providers.discovery.manual");
  return t(`发现 · ${discovery.path || "/models"}`, "providers.discovery.auto", discovery.path || "/models");
}

function openModels(provider, models) {
  const copy = el("button", { type: "button", class: "btn btn-sm btn-ghost", text: t("复制清单", "providers.models.copy") });
  copy.addEventListener("click", () => copyText(models.join("\n"), t("模型清单已复制", "providers.models.copied")));
  openDialog({
    title: t(`模型 · ${provider.id}`, "providers.models.title", provider.id),
    body: el("div", { class: "providers-model-dialog" }, [
      el("p", {
        class: "section-caption",
        text: t(
          `${models.length} 个模型，调用名已含前缀；可直接填入 OPENAI_MODEL。`,
          "providers.models.caption",
          models.length,
        ),
      }),
      el("ul", { class: "providers-model-list-dialog mono" }, models.map((model) => el("li", { text: model }))),
      copy,
    ]),
    actions: [{ label: t("关闭", "common.close") }],
  });
}

async function load() {
  try {
    await loadProviders();
  } catch (error) {
    toast(error.message, true);
    render({ providers: [] });
  }
}

async function deleteProvider(provider, button) {
  if (busy) return;
  const ok = await confirmDialog({
    title: t("删除提供商", "providers.confirm.deleteTitle"),
    message: t(
      `删除「${provider.id}」后，通过该提供商发出的请求将不再可用。确定删除？`,
      "providers.confirm.deleteBody",
      provider.id,
    ),
    confirmLabel: t("删除", "common.delete"),
    danger: true,
  });
  if (!ok) return;
  busy = true;
  button.disabled = true;
  const label = button.textContent;
  button.textContent = t("删除中…", "providers.deleting");
  try {
    await api(`/api/providers/${encodeURIComponent(provider.id)}`, { method: "DELETE" });
    await loadProviders();
    toast(t("提供商已删除", "providers.deleted"));
  } catch (error) {
    button.disabled = false;
    button.textContent = label;
    toast(error.message, true);
  } finally {
    busy = false;
  }
}

async function resetProvider(provider, button) {
  if (busy) return;
  const ok = await confirmDialog({
    title: t("恢复旧配置", "providers.confirm.resetTitle"),
    message: t(
      `「${provider.id}」的覆盖将被删除，该通道恢复使用配置中心的 Zen/Go 密钥、上游地址与匿名设置。确定恢复？`,
      "providers.confirm.resetBody",
      provider.id,
    ),
    confirmLabel: t("恢复", "providers.action.reset"),
    danger: true,
  });
  if (!ok) return;
  busy = true;
  button.disabled = true;
  const label = button.textContent;
  button.textContent = t("恢复中…", "providers.resetBusy");
  try {
    await api(`/api/providers/${encodeURIComponent(provider.id)}`, { method: "DELETE" });
    await loadProviders();
    toast(t("已恢复旧配置", "providers.resetDone"));
  } catch (error) {
    button.disabled = false;
    button.textContent = label;
    toast(error.message, true);
  } finally {
    busy = false;
  }
}

function headerPairs(headers) {
  if (!headers) return [];
  if (Array.isArray(headers))
    return headers.map((item) => [item.name ?? item.key ?? "", item.value ?? ""]);
  return Object.entries(headers);
}

function splitLines(value) {
  return value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

function editorField(labelText, control, { full = false, hint = "" } = {}) {
  const wrapper = el("div", { class: `field${full ? " full" : ""}` }, [
    el("label", { for: control.id, text: labelText }),
    control,
  ]);
  if (hint) wrapper.append(el("p", { class: "providers-hint", text: hint }));
  return wrapper;
}

function editorSection(title, children) {
  return el("section", { class: "providers-editor-section" }, [
    el("h3", { class: "providers-editor-title", text: title }),
    ...children,
  ]);
}

function openEditor(source, mode) {
  const isAdd = mode === "add";
  const isOverride =
    mode === "override" || (mode === "edit" && source?.origin === "override");
  const current = source || {
    id: "",
    kind: "openai-compatible",
    base_url: "",
    api_style: "openai",
    keys: [],
    headers: {},
    transforms: [],
    model_prefix: "",
    models: [],
    discovery: null,
  };

  const title = isAdd
    ? t("添加提供商", "providers.editor.add")
    : mode === "override"
      ? t("覆盖内置提供商", "providers.editor.override")
      : t("编辑提供商", "providers.editor.edit");

  const idInput = el("input", {
    id: "provider-id",
    value: current.id,
    autocomplete: "off",
    spellcheck: "false",
    disabled: !isAdd || isOverride,
  });
  const kindSelect = el("select", { id: "provider-kind", disabled: isOverride });
  if (!isAdd) kindSelect.append(el("option", { value: "opencode", text: "opencode" }));
  kindSelect.append(el("option", { value: "openai-compatible", text: "openai-compatible" }));
  kindSelect.value = current.kind || "openai-compatible";

  const apiStyleSelect = el("select", { id: "provider-api-style", disabled: isOverride });
  const baseUrlInput = el("input", {
    id: "provider-base-url",
    value: current.base_url || "",
    autocomplete: "off",
    spellcheck: "false",
    placeholder: "https://example.com/v1",
  });

  const connectionSection = editorSection(t("连接", "providers.field.connection"), [
    el("div", { class: "form-grid" }, [
      editorField(t("提供商 ID", "providers.field.id"), idInput, {
        hint: isAdd
          ? t("ID 将转为小写且不能与现有提供商重复。", "providers.hint.id")
          : t("现有提供商的 ID 不可修改。", "providers.hint.idLocked"),
      }),
      editorField(t("类型", "providers.field.kind"), kindSelect),
      editorField(t("Base URL", "providers.field.baseUrl"), baseUrlInput, { full: true }),
      editorField(t("接口风格", "providers.field.apiStyle"), apiStyleSelect),
    ]),
  ]);
  if (isOverride)
    connectionSection.append(
      el("p", {
        class: "config-warning",
        text: t(
          "覆盖后该内置通道改用这里的配置；配置中心的 Zen/Go 密钥、上游地址与匿名设置不再影响它。恢复旧配置即可还原。",
          "providers.hint.override",
        ),
      }),
    );

  const chipsHost = el("div", { id: "provider-key-chips", class: "chips providers-key-chips" });
  const removedKeys = new Set();
  const renderKeyChips = () => {
    chipsHost.replaceChildren();
    for (const key of current.keys || []) {
      if (removedKeys.has(key.id)) continue;
      const remove = el("button", {
        type: "button",
        title: t("移除", "common.remove"),
        "aria-label": t("移除", "common.remove"),
        text: "×",
      });
      remove.addEventListener("click", () => {
        removedKeys.add(key.id);
        renderKeyChips();
      });
      chipsHost.append(
        el("span", { class: "chip" }, [el("span", { text: key.display || "••••" }), remove]),
      );
    }
    if (!chipsHost.childElementCount)
      chipsHost.append(
        el("span", { class: "providers-muted", text: t("无已有密钥", "providers.keys.none") }),
      );
  };
  renderKeyChips();

  const newKeysInput = el("textarea", {
    id: "provider-new-keys",
    rows: "4",
    spellcheck: "false",
    placeholder: t("每行一个密钥", "providers.hint.keysPlaceholder"),
  });

  const headerRows = el("div", { id: "provider-header-rows", class: "providers-header-rows" });
  const addHeaderRow = (name = "", value = "") => {
    const nameInput = el("input", {
      type: "text",
      class: "providers-header-name",
      value: name,
      autocomplete: "off",
      spellcheck: "false",
      placeholder: t("名称", "providers.field.headerName"),
      "aria-label": t("请求头名称", "providers.field.headerName"),
    });
    const valueInput = el("input", {
      type: "text",
      class: "providers-header-value",
      value: value,
      autocomplete: "off",
      spellcheck: "false",
      placeholder: t("值", "providers.field.headerValue"),
      "aria-label": t("请求头的值", "providers.field.headerValue"),
    });
    const remove = el("button", {
      type: "button",
      class: "btn btn-sm btn-ghost providers-header-remove",
      text: t("移除", "common.remove"),
    });
    const row = el("div", { class: "providers-header-row" }, [nameInput, valueInput, remove]);
    remove.addEventListener("click", () => row.remove());
    headerRows.append(row);
  };
  for (const [name, value] of headerPairs(current.headers)) addHeaderRow(name, value);
  const addHeader = el("button", {
    type: "button",
    class: "btn btn-sm btn-ghost",
    text: t("添加请求头", "providers.action.addHeader"),
  });
  addHeader.addEventListener("click", () => addHeaderRow());

  const authSection = editorSection(t("认证", "providers.field.authentication"), [
    editorField(t("已有密钥", "providers.field.keys"), chipsHost, {
      hint: t("移除后保存即不再使用该密钥；密钥只以掩码显示。", "providers.hint.keys"),
    }),
    editorField(t("新增密钥", "providers.field.newKeys"), newKeysInput),
    editorField(t("请求头", "providers.field.headers"), el("div", {}, [headerRows, addHeader]), {
      hint: t("名称不能为空，且不能包含冒号或换行。", "providers.hint.headers"),
    }),
  ]);

  const modelsInput = el("textarea", {
    id: "provider-models",
    rows: "4",
    spellcheck: "false",
    placeholder: t("每行一个模型", "providers.hint.modelsPlaceholder"),
  });
  modelsInput.value = (current.models || []).join("\n");
  const prefixInput = el("input", {
    id: "provider-model-prefix",
    value: current.model_prefix || "",
    autocomplete: "off",
    spellcheck: "false",
  });
  const shapeCheckbox = el("input", { type: "checkbox", id: "provider-agent-shape" });
  shapeCheckbox.checked =
    isOverride || (current.transforms || []).includes(AGENT_SHAPE);
  if (isOverride) shapeCheckbox.disabled = true;
  const shapeField = el("label", { class: "check providers-check", for: "provider-agent-shape" }, [
    shapeCheckbox,
    el("span", { text: t("opencode-agent-shape 请求整形", "providers.field.agentShape") }),
  ]);
  const modelsSection = editorSection(t("模型", "providers.field.models"), [
    editorField(t("模型列表", "providers.field.modelList"), modelsInput, {
      hint: t("每行一个模型，可留空由模型发现自动填充。", "providers.hint.models"),
    }),
    editorField(t("模型前缀", "providers.field.modelPrefix"), prefixInput, {
      hint: t("客户端使用“前缀/模型名”调用，转发时会去掉该前缀。", "providers.hint.modelPrefix"),
    }),
  ]);

  const discoveryMode = el("select", { id: "provider-discovery-mode" });
  discoveryMode.append(
    el("option", { value: "off", text: t("关闭", "common.off") }),
    el("option", { value: "openai", text: "openai" }),
  );
  discoveryMode.value = current.discovery?.mode || "off";
  const discoveryPath = el("input", {
    id: "provider-discovery-path",
    value: current.discovery?.path || "/models",
    autocomplete: "off",
    spellcheck: "false",
  });
  const syncDiscoveryPath = () => {
    const off = discoveryMode.value === "off";
    discoveryPath.disabled = off;
    if (!off && !discoveryPath.value.trim()) discoveryPath.value = "/models";
  };
  discoveryMode.addEventListener("change", syncDiscoveryPath);
  syncDiscoveryPath();
  const discoverySection = editorSection(t("模型发现", "providers.field.discovery"), [
    el("div", { class: "form-grid" }, [
      editorField(t("模式", "providers.field.mode"), discoveryMode),
      editorField(t("路径", "providers.field.path"), discoveryPath),
    ]),
  ]);

  const errorNode = el("p", {
    class: "form-error providers-editor-error",
    role: "alert",
    "aria-live": "assertive",
    tabindex: "-1",
  });

  const body = el("div", { class: "providers-editor" }, [
    connectionSection,
    authSection,
    modelsSection,
    errorNode,
  ]);

  const populateStyles = (kind, selected) => {
    const styles = kind === "opencode" ? OPENCODE_STYLES : COMPATIBLE_STYLES;
    apiStyleSelect.replaceChildren(
      ...styles.map((value) => el("option", { value, text: value })),
    );
    apiStyleSelect.value = styles.includes(selected) ? selected : styles[0];
  };
  populateStyles(kindSelect.value, current.api_style);

  const syncKindSections = () => {
    const kind = kindSelect.value;
    if (kind === "opencode") {
      if (!shapeField.isConnected) modelsSection.append(shapeField);
    } else {
      shapeField.remove();
    }
    if (kind === "openai-compatible") {
      if (!discoverySection.isConnected) body.insertBefore(discoverySection, errorNode);
    } else {
      discoverySection.remove();
    }
  };
  syncKindSections();

  kindSelect.addEventListener("change", () => {
    populateStyles(kindSelect.value, "");
    syncKindSections();
  });

  let dialog;
  let saving = false;

  const setSaving = (value) => {
    saving = value;
    const saveButton = dialog?.dialog?.querySelector(".dialog-actions .btn-primary");
    if (!saveButton) return;
    saveButton.disabled = value;
    saveButton.textContent = value ? t("保存中…", "providers.saving") : t("保存", "common.save");
  };

  const collect = () => {
    const kind = kindSelect.value;
    const id = idInput.value.trim().toLowerCase();
    if (!id) return { error: t("请填写提供商 ID", "providers.error.idRequired") };
    const duplicates = providerList().some(
      (provider) => provider.id === id && provider.id !== current.id,
    );
    if (duplicates)
      return { error: t(`提供商 ID「${id}」已存在`, "providers.error.idDuplicate", id) };

    const baseUrl = baseUrlInput.value.trim();
    let parsed;
    try {
      parsed = new URL(baseUrl);
    } catch {
      parsed = null;
    }
    if (!parsed || (parsed.protocol !== "http:" && parsed.protocol !== "https:"))
      return { error: t("Base URL 必须是 http 或 https 地址", "providers.error.url") };

    const apiStyle = apiStyleSelect.value;
    const styles = kind === "opencode" ? OPENCODE_STYLES : COMPATIBLE_STYLES;
    if (!styles.includes(apiStyle))
      return { error: t("请选择与提供商类型匹配的接口风格", "providers.error.apiStyle") };

    const keys = [];
    for (const key of current.keys || []) {
      if (!removedKeys.has(key.id)) keys.push({ id: key.id });
    }
    for (const value of splitLines(newKeysInput.value)) keys.push({ value });

    const headers = {};
    for (const row of headerRows.querySelectorAll(".providers-header-row")) {
      const name = row.querySelector(".providers-header-name").value.trim();
      const value = row.querySelector(".providers-header-value").value;
      if (!name && !value.trim()) continue;
      if (!name)
        return { error: t("请求头名称不能为空", "providers.error.headerName") };
      if (/[\r\n]/.test(name))
        return { error: t(`请求头名称「${name}」不能包含换行`, "providers.error.headerCrlf", name) };
      if (name.includes(":"))
        return { error: t(`请求头名称「${name}」不能包含冒号`, "providers.error.headerColon", name) };
      if (/[\r\n]/.test(value))
        return { error: t(`请求头「${name}」的值不能包含换行`, "providers.error.headerCrlf", name) };
      headers[name] = value;
    }

    const transforms = [];
    if (kind === "opencode" && shapeCheckbox.checked) transforms.push(AGENT_SHAPE);

    const models = [...new Set(splitLines(modelsInput.value))];

    let discovery = null;
    if (kind === "openai-compatible") {
      const discoveryModeValue = discoveryMode.value;
      if (discoveryModeValue === "openai") {
        let path = discoveryPath.value.trim();
        if (!path) path = "/models";
        if (!path.startsWith("/"))
          return { error: t("模型发现路径必须以 / 开头", "providers.error.discoveryPath") };
        discovery = { mode: "openai", path };
      }
    }

    return {
      value: {
        id,
        kind,
        base_url: baseUrl,
        api_style: apiStyle,
        keys,
        headers,
        transforms,
        model_prefix: prefixInput.value.trim(),
        models,
        discovery,
      },
    };
  };

  const submit = async (close) => {
    if (saving || busy) return;
    if (!store.get("providers")) {
      errorNode.textContent = t("请先刷新提供商列表", "providers.error.notLoaded");
      errorNode.focus();
      return;
    }
    const result = collect();
    if (result.error) {
      errorNode.textContent = result.error;
      errorNode.focus();
      return;
    }
    errorNode.textContent = "";
    setSaving(true);
    try {
      const payload = providerList()
        .filter((provider) => provider.origin !== "builtin")
        .filter((provider) => provider.id !== result.value.id)
        .map(toPayload);
      payload.push(result.value);
      await api("/api/providers", {
        method: "PUT",
        body: JSON.stringify({ providers: payload }),
      });
      await loadProviders();
      toast(t("提供商已保存", "providers.saved"));
      close();
    } catch (error) {
      errorNode.textContent = error.message;
      toast(error.message, true);
    } finally {
      setSaving(false);
    }
  };

  dialog = openDialog({
    title,
    size: "dialog-drawer",
    body,
    actions: [
      { label: t("取消", "common.cancel") },
      {
        label: t("保存", "common.save"),
        kind: "btn-primary",
        onClick: (close) => submit(close),
      },
    ],
  });
  const focusTarget = dialog.dialog.querySelector(
    "input:not(:disabled), select:not(:disabled), textarea:not(:disabled)",
  );
  focusTarget?.focus();
}

function toPayload(provider) {
  const keys = [];
  for (const key of provider.keys || []) {
    if (key.id) keys.push({ id: key.id });
    else if (key.value) keys.push({ value: key.value });
  }
  const headers = {};
  for (const [name, value] of headerPairs(provider.headers)) headers[name] = value;
  const transforms = (provider.transforms || []).filter(Boolean);
  const discovery =
    provider.kind === "openai-compatible" && provider.discovery
      ? { mode: provider.discovery.mode || "off", path: provider.discovery.path || "" }
      : null;
  return {
    id: provider.id,
    kind: provider.kind,
    base_url: provider.base_url,
    api_style: provider.api_style,
    keys,
    headers,
    transforms,
    model_prefix: provider.model_prefix || "",
    models: [...(provider.models || [])],
    discovery,
  };
}

const openAddEditor = () => {
  if (!store.get("providers")) {
    toast(t("请先刷新提供商列表", "providers.error.notLoaded"), true);
    return;
  }
  openEditor(null, "add");
};

export default {
  id: "providers",
  title: "上游提供商",
  sub: "管理内置 OpenCode 通道与自定义 OpenAI 兼容上游；密钥只显示掩码。",
  show() {
    if (!store.get("providers")) load();
    else render(store.get("providers"));
  },
  refresh() {
    return loadProviders();
  },
  init() {
    store.on("providers", render);
    $("#providers-add")?.addEventListener("click", openAddEditor);
    $("#providers-empty-add")?.addEventListener("click", openAddEditor);
    $("#providers-search")?.addEventListener("input", (event) => {
      filters.query = event.target.value.trim().toLowerCase();
      render(store.get("providers"));
    });
    $$("#page-providers .chip-filter").forEach((button) => {
      button.addEventListener("click", () => {
        filters.kind = button.dataset.filter;
        $$("#page-providers .chip-filter").forEach((chip) => {
          const active = chip === button;
          chip.classList.toggle("active", active);
          chip.setAttribute("aria-pressed", active ? "true" : "false");
        });
        render(store.get("providers"));
      });
    });
    onChange(() => render(store.get("providers")));
  },
};
