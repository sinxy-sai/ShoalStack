import { icon } from "./icons.js";

type Project = { name: string; limit: number; memoryMiB: number; storageMiB: number };
type Volume = {
  id: string;
  name: string;
  project: string;
  host: string;
  diskMiB: number;
  attachedTo?: string;
  snapshot?: boolean;
  movingTo?: string;
};
const x86 = (name: string) => /\.(x86|iso|raw|qcow2)$/.test(name);
type Flavor = { cpus: number; name: string; memoryMiB: number; diskMiB: number };
type Rule = { protocol: string; port: number; guestPort: number };
type Group = { project: string; name: string; rules: Rule[] };
type VM = Flavor & {
  ingress?: { ip: string; group: string; rules: Rule[] };
  autoRecover?: boolean;
  desiredRunning?: boolean;
  accelerator?: string;
  id: string;
  project: string;
  host: string;
  network: string;
  image: string;
  state: string;
  snapshot: boolean;
  started?: number;
  created: number;
  cpuNs: number;
  txBytes: number;
  rxBytes: number;
  error?: string;
};
type Host = {
  fabric?: string;
  maintenance?: boolean;
  faults?: string[];
  zone?: string;
  name: string;
  online: boolean;
  images: string[] | null;
  slots: number;
  memoryMiB: number;
  storageMiB: number;
  usedSlots: number;
  usedMiB: number;
  usedDiskMiB: number;
};
type Overview = {
  stacks: { project: string; name: string; state: string; members: string[] }[];
  statements: {
    project: string;
    month: string;
    coveredSeconds: number;
    unmeteredSeconds: number;
    vcpuSeconds: number;
    memoryMiBSeconds: number;
    diskMiBSeconds: number;
    costMicro: number;
  }[];
  securityGroups: Group[];
  floatingIPs: { ip: string; project: string }[];
  volumes: Volume[];
  admin: boolean;
  projects: Project[];
  instances: VM[];
  flavors: Flavor[];
  hosts: Host[];
  events: { name: string; project: string; action: string; at: number }[];
};

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;
const esc = (s: unknown) =>
  String(s ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
const dates = (n: number) => new Date(n * 1000).toLocaleString("zh-CN", { hour12: false });
const states: Record<string, string> = {
  running: "运行中",
  paused: "已暂停",
  stopped: "已关机",
  error: "异常",
  offline: "离线",
  unknown: "状态未知",
  queued: "排队中",
  done: "已完成",
  failed: "失败",
  cancelled: "已取消",
  cancelling: "正在取消",
  inspect: "需核对",
  interrupted: "已中断",
  online: "在线",
};
const actions: Record<string, string> = {
  migrate: "在线迁移",
  "enable-recovery": "启用自动恢复",
  "disable-recovery": "关闭自动恢复",
  associate: "绑定弹性 IP",
  disassociate: "解绑弹性 IP",
  "group-create": "创建安全组",
  "group-delete": "删除安全组",
  "ip-allocate": "分配弹性 IP",
  "ip-release": "释放弹性 IP",
  "volume-create": "创建硬盘",
  "volume-attach": "挂载硬盘",
  "volume-detach": "卸载硬盘",
  "volume-delete": "删除硬盘",
  start: "启动",
  shutdown: "正常关机",
  backup: "导出备份",
  "stack-create": "编排创建",
  "stack-delete": "编排删除",
  "volume-hot-attach": "在线挂载",
  "volume-hot-detach": "在线卸载",
  eject: "弹出光盘",
  stop: "强制关机",
  pause: "暂停",
  resume: "继续",
  restart: "强制重启",
  snapshot: "创建快照",
  restore: "恢复快照",
  "discard-snapshot": "删除快照",
  delete: "删除实例",
  create: "创建实例",
  project: "创建项目",
  rotate: "重置令牌",
  remove: "删除项目",
};
const pages: Record<string, string> = {
  instances: "云主机",
  image: "镜像",
  stacks: "资源栈",
  disk: "云硬盘",
  network: "虚拟网络",
  addresses: "弹性 IP",
  groups: "安全组",
  subnets: "子网",
  services: "负载均衡",
  host: "计算节点",
  monitoring: "监控告警",
  users: "用户与权限",
  audit: "审计日志",
  tasks: "任务",
  project: "项目与配额",
  billing: "用量账单",
  history: "操作记录",
};
const select = $<HTMLSelectElement>("project");
const modal = $<HTMLDialogElement>("modal");
const search = $<HTMLInputElement>("query");
const filter = $<HTMLSelectElement>("filter");
let token = sessionStorage.getItem("shoal.token") ?? "";
let data: Overview;
let page = "instances";
let project = sessionStorage.getItem("shoal.project") ?? "default";
let items: VM[] = [];
let images: string[] = [];
let consoleID = "";
let epoch = 0;
let busy = false;
let toastTimer: number;

function toast(t: string) {
  if (modal.open) {
    const hint = modal.querySelector(".hint") ?? modal.appendChild(document.createElement("p"));
    hint.className = "hint error";
    hint.setAttribute("role", "alert");
    hint.textContent = t;
    return;
  }
  $("toast").textContent = t;
  $("toast").hidden = false;
  clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => ($("toast").hidden = true), 4000);
}
function logout() {
  token = "";
  page = "instances";
  viewRequest++;
  epoch++;
  sessionStorage.removeItem("shoal.token");
  modal.close();
  $("login").hidden = false;
  $("shell").hidden = true;
}
async function api<T>(path: string, method = "GET", body?: unknown, asyncTask = false): Promise<T> {
  const auth = token;
  const res = await fetch("/api/v1/" + path, {
    method,
    headers: {
      ...(asyncTask
        ? {
            Prefer: "respond-async",
            "Idempotency-Key": Array.from(crypto.getRandomValues(new Uint8Array(16)), (v) =>
              v.toString(16).padStart(2, "0"),
            ).join(""),
          }
        : {}),
      Authorization: "Bearer " + auth,
      "Content-Type": body instanceof File ? "application/octet-stream" : "application/json",
    },
    body: body instanceof File ? body : body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(
      body instanceof File ||
        path === "instances" ||
        path === "stacks" ||
        path.endsWith("/snapshot") ||
        path.endsWith("/backup")
        ? 1800000
        : 55000,
    ),
  });
  if (res.status === 401 && token === auth) {
    logout();
    throw Error("访问令牌无效或已重置。");
  }
  const json = await res.json();
  if (!res.ok) throw Error(json.error || res.statusText);
  return json;
}
const button = (op: string, label: string, id = "", cls = "", glyph = "") =>
  `<button type="button" class="${cls}" data-do="${op}" data-id="${esc(id)}" aria-label="${esc(label)}" title="${esc(label)}">${glyph ? icon(glyph) : ""}${cls === "icon" ? "" : esc(label)}</button>`;
const status = (s: string) => `<span class="status ${esc(s)}">${esc(states[s] || s)}</span>`;
const options = (values: string[]) => values.map((x) => `<option>${esc(x)}</option>`).join("");
const pill = (s: string) => `<span class="pill">${esc(s)}</span>`;

async function refresh() {
  const revision = ++epoch;
  try {
    const next = await api<Overview>("overview");
    if (revision !== epoch) return;
    data = next;
    $("login").hidden = true;
    $("shell").hidden = false;
    sessionStorage.setItem("shoal.token", token);
    if (!data.projects.some((p) => p.name === project)) project = data.projects[0]!.name;
    const opts = options(data.projects.map((p) => p.name));
    if (select.innerHTML !== opts) select.innerHTML = opts;
    select.value = project;
    items = data.instances.filter((d) => d.project === project);
    images = Array.from(new Set(data.hosts.flatMap((h) => h.images ?? []))).sort();
    $("sync").textContent = "更新于 " + new Date().toLocaleTimeString("zh-CN", { hour12: false });
    $("alert").hidden = data.hosts.every((h) => h.online);
    $("alert").textContent = "部分节点离线，离线资源显示上次已知信息，当前状态未知，清单不全时暂停创建。";
    draw();
  } catch (e) {
    if (!token || !$("login").hidden) $("loginError").textContent = (e as Error).message;
    else {
      $("alert").hidden = false;
      $("alert").textContent = "更新失败，显示上一次的结果。" + (e as Error).message;
    }
  }
}

function stat(glyph: string, title: string, used: number, quota: number, unit: string) {
  return `<article><div>${icon(glyph)}${title}</div><strong>${used}</strong><span> / ${quota} ${unit}</span><progress max="${quota}" value="${used}"></progress></article>`;
}
function volumes() {
  return data.volumes.filter((v) => v.project === project);
}
function draw() {
  const nav = Object.entries(pages)
    .map(([key, title]) => {
      if (!data.admin && adminViews.includes(key)) return "";
      const group =
        key === "instances"
          ? "计算资源"
          : key === "disk"
            ? "存储与网络"
            : key === (data.admin ? "host" : "project")
              ? "管理"
              : "";
      return (
        (group ? `<span class="label">${group}</span>` : "") +
        button("nav", title, key, key === page ? "selected" : "", key)
      );
    })
    .join("");
  if ($("nav").innerHTML !== nav) $("nav").innerHTML = nav;
  const role = data.admin ? "管理员" : "项目成员";
  $("avatar").innerHTML = icon("user") + role;
  $("title").textContent = pages[page]!;
  $("crumb").textContent = pages[page]!;
  $("primary").innerHTML =
    page === "subnets"
      ? button("newSubnet", "创建子网", "", "primary", "plus")
      : page === "users" && data.admin
        ? button("newUser", "添加用户", "", "primary", "plus")
        : page === "stacks"
          ? button("newStack", "部署资源栈", "", "primary", "plus")
          : page === "instances"
            ? button("new", "创建实例", "", "primary", "plus")
            : page === "addresses"
              ? button("allocate", "分配弹性 IP", "", "primary", "plus")
              : page === "groups"
                ? button("newGroup", "创建安全组", "", "primary", "plus")
                : page === "disk"
                  ? button("newVolume", "创建云硬盘", "", "primary", "plus")
                  : page === "project" && data.admin
                    ? button("add", "创建项目", "", "primary", "plus")
                    : page === "image" && data.admin
                      ? button("newFlavor", "新增规格", "", "link") +
                        button("upload", "导入镜像", "", "primary", "plus")
                      : "";
  const p = data.projects.find((p) => p.name === project)!;
  const sum = (f: (d: VM) => number) => items.reduce((s, d) => s + f(d), 0);
  $("stats").hidden = page !== "instances";
  $("stats").innerHTML =
    stat("instances", "实例配额", items.length, p.limit, "台") +
    stat(
      "cpu",
      "运行 vCPU",
      sum((d) => (d.state === "running" ? d.cpus : 0)),
      sum((d) => d.cpus),
      "核",
    ) +
    stat(
      "ram",
      "已分配内存",
      sum((d) => d.memoryMiB),
      p.memoryMiB,
      "MiB",
    ) +
    stat(
      "disk",
      "硬盘与快照",
      sum((d) => d.diskMiB * (d.snapshot ? 2 : 1)) + volumes().reduce((s, v) => s + v.diskMiB, 0),
      p.storageMiB,
      "MiB",
    );
  search.parentElement!.hidden = page !== "instances";
  filter.hidden = page !== "instances";
  $("foot").textContent = "ShoalStack   /   ReefVirt   /   MinnowVM     ·     RV32IMA + x86_64";
  renderTable();
}
function table(title: string, headers: string[], rows: string[][], empty = "暂无数据") {
  $("caption").innerHTML = esc(title) + ` <small>${rows.length}</small>`;
  const html = rows.length
    ? `<div class="scroll"><table><thead><tr>${headers.map((h) => `<th>${h}</th>`).join("")}</tr></thead><tbody>${rows.map((row) => `<tr>${row.map((t, i) => `<td data-label="${esc(headers[i])}">${$("content").classList.contains("resources") ? `<div>${t}</div>` : t}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`
    : `<div class="empty">${icon(page)}<h3>${esc(empty)}</h3>${!items.length && page === "instances" ? "<p>从镜像启动第一台云主机，即可在这里查看状态与串口输出。</p>" : ""}</div>`;
  if ($("content").innerHTML !== html) $("content").innerHTML = html;
}
function segment(d: VM) {
  const fabric = data.hosts.find((h) => h.name === d.host)?.fabric;
  return (fabric ? "fabric-" + fabric : "host-" + d.host) + "/" + d.network;
}
function groups() {
  return data.securityGroups.filter((g) => g.project === project);
}
type Job = {
  stage?: string;
  node?: string;
  id: string;
  path: string;
  state: string;
  updated: number;
  status?: number;
  resource?: string;
};
const operational = ["subnets", "users", "monitoring", "tasks", "services", "audit"];
const adminViews = ["host", "users", "monitoring", "audit"];
let viewRequest = 0;
async function renderOps(view: string, rev: number) {
  const live = () => rev === viewRequest && page === view && token !== "";
  const scoped = (v: { project: string }) => v.project === project;
  try {
    if (view === "tasks") {
      const list = await api<Job[]>("tasks");
      if (live())
        table(
          data.admin ? "全局任务" : "我的任务",
          ["任务编号", "请求", "状态", "更新时间", "结果", "操作"],
          list
            .reverse()
            .map((t) => [
              esc(t.id),
              esc(t.path.replace("/api/v1/", "")),
              status(t.state) + (t.node ? "<code>" + esc(t.node) + " · " + esc(t.stage) + "</code>" : ""),
              dates(t.updated),
              esc(t.resource || t.status || "—"),
              ["queued", "running"].includes(t.state)
                ? button("cancelJob", "取消", t.id, "link danger")
                : data.admin && t.state === "inspect" && t.node
                  ? button("resolveTask", "核对", t.id, "link")
                  : "—",
            ]),
        );
    } else if (view === "subnets") {
      const list = await api<{
        subnets:
          | { name: string; project: string; vpc: string; cidr: string; gateway?: string; dns?: string }[]
          | null;
        leases: { project: string; network: string; ip: string; pendingHost?: string }[] | null;
      }>("subnets");
      if (live())
        table(
          "子网与固定地址",
          ["名称", "VPC", "网段", "网关 / DNS", "租约", "操作"],
          (list.subnets ?? []).filter(scoped).map((n) => [
            esc(n.name),
            esc(n.vpc),
            esc(n.cidr),
            esc((n.gateway || "—") + " / " + (n.dns || "—")),
            (list.leases ?? [])
              .filter((l) => scoped(l) && l.network === n.name)
              .map((l) => esc(l.ip) + (l.pendingHost ? " (待确认)" : ""))
              .join("<br>") || "—",
            button("dropSubnet", "删除", n.name, "link danger"),
          ]),
        );
    } else if (view === "users") {
      const list = await api<{ project: string; name: string; role: string; expires: number }[]>("users");
      if (live())
        table(
          "项目用户",
          ["用户", "角色", "有效期至", "操作"],
          list
            .filter(scoped)
            .map((u) => [
              esc(u.name),
              pill(u.role),
              dates(u.expires),
              button("dropUser", "撤销", u.name, "link danger"),
            ]),
        );
    } else if (view === "services") {
      const list =
        await api<{ project: string; name: string; healthy: number; active: number; capacity: number }[]>(
          "services",
        );
      if (live())
        table(
          "服务后端",
          ["服务", "健康", "总数", "活跃连接"],
          list
            .filter(scoped)
            .map((s) => [esc(s.name), String(s.healthy), String(s.capacity), String(s.active)]),
          "当前项目没有配置服务",
        );
    } else {
      const list = await api<{
        samples:
          | {
              at: number;
              host: string;
              online: boolean;
              guests: number;
              usedMiB: number;
              usedDiskMiB: number;
            }[]
          | null;
        alerts: string[] | null;
        audit: { at: number; user: string; scope: string; action: string; status: number }[] | null;
      }>("monitoring");
      if (!live()) return;
      if (view === "audit") {
        table(
          "全局审计 · 最近 500 条",
          ["时间", "身份", "项目", "请求", "状态码"],
          (list.audit ?? [])
            .reverse()
            .map((a) => [dates(a.at), esc(a.user), esc(a.scope || "—"), esc(a.action), String(a.status)]),
        );
      } else {
        const recent = new Map((list.samples ?? []).map((x) => [x.host, x]));
        table(
          "节点最近采样",
          ["节点", "状态", "实例", "内存 MiB", "磁盘 MiB", "采样时间"],
          [...recent.values()].map((x) => [
            esc(x.host),
            status(x.online ? "online" : "offline"),
            String(x.guests),
            String(x.usedMiB),
            String(x.usedDiskMiB),
            dates(x.at),
          ]),
          "等待首次采样",
        );
        if (list.alerts?.length)
          $("content").insertAdjacentHTML(
            "afterbegin",
            '<p class="hint error" role="alert">' + list.alerts.map(esc).join("<br>") + "</p>",
          );
      }
    }
  } catch (e) {
    if (live()) table(pages[view]!, [], [], (e as Error).message);
  }
}
async function enqueue(path: string, body?: unknown) {
  const t = await api<Job>(path, "POST", body, true);
  modal.close();
  go("tasks");
  toast("已提交任务 " + t.id);
}

function renderTable() {
  if (!data) return;
  $("content").classList.toggle("machines", page === "instances");
  $("content").classList.toggle(
    "resources",
    [...operational, "groups", "addresses", "disk", "network", "stacks", "billing"].includes(page),
  );
  const rev = ++viewRequest;
  if (operational.includes(page)) {
    void renderOps(page, rev);
    return;
  }
  const rows = items.filter(
    (d) =>
      (!filter.value || d.state === filter.value) &&
      (d.name + " " + d.id).toLowerCase().includes(search.value.trim().toLowerCase()),
  );
  switch (page) {
    case "instances":
      table(
        "实例列表",
        ["名称 / ID", "状态", "镜像", "配置", "网络", "计算节点", "操作"],
        rows.map((d) => [
          button("details", d.name, d.id, "link") + `<code>${esc(d.id)}</code>`,
          status(d.state),
          esc(d.image),
          `${d.cpus} 核 · ${d.memoryMiB} MiB<small>${d.diskMiB} MiB 磁盘</small>`,
          pill(d.network),
          esc(d.host),
          button("console", "串口控制台", d.id, "icon", "terminal") +
            (d.state === "running"
              ? button("pause", "暂停", d.id, "icon", "pause")
              : d.state === "paused"
                ? button("resume", "继续", d.id, "icon", "play")
                : button("start", "启动", d.id, "icon", "play")) +
            button("details", "详情与操作", d.id, "icon", "more"),
        ]),
        items.length ? "没有匹配的云主机" : "当前项目还没有云主机",
      );
      break;
    case "disk":
      table(
        "云硬盘与实例磁盘",
        ["名称", "类型", "容量", "节点", "挂载实例", "操作"],
        [
          ...volumes().map((v) => [
            esc(v.name) + "<code>" + esc(v.id) + "</code>",
            v.snapshot ? "只读快照" : v.movingTo ? "交接中" : "独立卷",
            v.diskMiB + " MiB",
            esc(v.host),
            esc(items.find((d) => d.id === v.attachedTo)?.name ?? "未挂载"),
            v.attachedTo
              ? button("detach", "卸载", v.id, "link")
              : (v.snapshot || v.movingTo ? "" : button("attach", "挂载", v.id, "link")) +
                button("diskOps", "管理", v.id, "link") +
                (v.movingTo ? "" : button("dropVolume", "删除", v.id, "link danger")),
          ]),
          ...items.map((d) => [
            esc(d.name) + "-root",
            d.snapshot ? "实例盘 · 已快照" : "实例盘",
            d.diskMiB + " MiB",
            esc(d.host),
            esc(d.name),
            button("details", "管理", d.id, "link"),
          ]),
        ],
        "可创建独立卷并挂载到同节点实例",
      );
      break;
    case "image":
      table(
        "可启动镜像",
        ["镜像名称", "架构", "引导方式", "可用节点", "操作"],
        images.map((name) => [
          esc(name),
          x86(name) ? "x86_64" : "RV32IMA",
          name.endsWith(".x86")
            ? "Linux · initrd"
            : x86(name)
              ? name.endsWith(".iso")
                ? "安装光盘"
                : "系统盘"
              : name.endsWith(".linux")
                ? "Linux NOMMU · shell"
                : "裸机 / 原始镜像",
          esc(
            data.hosts
              .filter((h) => h.images?.includes(name))
              .map((h) => h.name)
              .join(", "),
          ),
          button("new", "启动实例", name, "link"),
        ]),
        "请在计算节点的镜像目录中添加 .bin、.linux 或配对的 .x86 和 .initrd 文件",
      );
      break;
    case "addresses":
      table(
        "弹性 IP",
        ["地址", "实例", "计算节点", "安全组", "操作"],
        data.floatingIPs
          .filter((a) => a.project === project)
          .map((a) => {
            const d = items.find((d) => d.ingress?.ip === a.ip);
            return [
              esc(a.ip),
              esc(d?.name ?? "未绑定"),
              esc(d?.host ?? "—"),
              esc(d?.ingress?.group ?? "—"),
              d
                ? button("unbind", "解绑", d.id, "link")
                : button("bind", "绑定", a.ip, "link") + button("release", "释放", a.ip, "link danger"),
            ];
          }),
        "请先由管理员配置地址池，再为项目分配地址",
      );
      break;
    case "groups":
      table(
        "安全组 · 弹性 IP 入站",
        ["名称", "放行规则（宿主端口 → 客机端口）", "关联实例", "操作"],
        groups().map((g) => [
          esc(g.name),
          g.rules
            .map((r) => esc(r.protocol.toUpperCase() + " " + r.port + " → " + r.guestPort))
            .join("<br>") || "全部拒绝",
          esc(
            items
              .filter((d) => d.ingress?.group === g.name)
              .map((d) => d.name)
              .join(", ") || "—",
          ),
          button("dropGroup", "删除", g.name, "link danger"),
        ]),
        "未配置规则的弹性 IP 默认拒绝入站",
      );
      break;
    case "network":
      table(
        "项目内虚拟交换网络",
        ["网络名称", "计算节点", "实例", "发送", "接收", "操作"],
        Array.from(new Map(items.map((i) => [segment(i), i])).values()).map((member) => {
          const vm = items.filter((i) => segment(i) === segment(member));
          return [
            pill(member.network),
            esc([...new Set(vm.map((d) => d.host))].join(", ")),
            esc(vm.map((i) => i.name).join(", ")),
            vm.reduce((s, d) => s + d.txBytes, 0) + " B",
            vm.reduce((s, d) => s + d.rxBytes, 0) + " B",
            button("neighbor", "在此网络创建", member.id, "link"),
          ];
        }),
        "创建云主机时可指定网络名",
      );
      break;
    case "host":
      table(
        "宿主资源池",
        ["名称", "状态", "运行与暂停", "内存 (MiB)", "磁盘 (MiB)", "镜像", "维护"],
        data.hosts.map((h) => [
          esc(h.name),
          status(h.online ? (h.maintenance ? "维护中" : "online") : "offline") + esc(h.faults?.join(", ")),
          ...(!h.online
            ? ["—", "—", "—", "—", "—"]
            : [
                h.usedSlots + " / " + h.slots,
                h.usedMiB + " / " + h.memoryMiB,
                h.usedDiskMiB + " / " + h.storageMiB,
                esc(h.images?.join(", ")),
                h.maintenance
                  ? button("evacuate", "迁出", h.name, "link") +
                    button("activate", "恢复调度", h.name, "link")
                  : button("drain", "暂停调度", h.name, "link"),
              ]),
        ]),
      );
      break;
    case "project":
      table(
        "项目配额",
        ["项目", "实例上限", "内存上限", "存储上限", "操作"],
        data.projects.map((p) => [
          esc(p.name),
          String(p.limit),
          p.memoryMiB + " MiB",
          p.storageMiB + " MiB",
          button("switch", "切换", p.name, "link") +
            (data.admin
              ? button("rotate", "重置令牌", p.name, "link") +
                (p.name !== "default" ? button("remove", "删除", p.name, "danger link") : "")
              : ""),
        ]),
      );
      break;
    case "stacks":
      table(
        "部署记录",
        ["资源栈", "部署状态", "成员", "操作"],
        data.stacks
          .filter((st) => st.project === project)
          .map((st) => [
            esc(st.name),
            esc(
              (
                { ready: "完成", degraded: "成员缺失", partial: "部分完成", creating: "部署中" } as Record<
                  string,
                  string
                >
              )[st.state] ?? st.state,
            ),
            st.members.map((id) => esc(items.find((vm) => vm.id === id)?.name ?? id)).join(" · "),
            button("retryStack", "补建 / 追加", st.name, "link") +
              button("removeStack", "删除资源栈", st.name, "danger link"),
          ]),
        "当前项目尚未部署资源栈",
      );
      break;
    case "billing":
      table(
        "月度估算 · UTC",
        ["月份", "采样小时", "未计量秒数", "vCPU 小时", "内存 GiB 时", "磁盘 GiB 时", "估算费用"],
        data.statements
          .filter((x) => x.project === project)
          .reverse()
          .map((x) => [
            esc(x.month),
            (x.coveredSeconds / 3600).toFixed(3),
            String(x.unmeteredSeconds ?? 0),
            (x.vcpuSeconds / 3600).toFixed(3),
            (x.memoryMiBSeconds / 3686400).toFixed(3),
            (x.diskMiBSeconds / 3686400).toFixed(3),
            (x.costMicro / 1e6).toFixed(6),
          ]),
        "等待两次完整采样，约需 30 秒",
      );
      break;
    case "history":
      table(
        "近期操作",
        ["时间", "资源", "操作", "项目"],
        data.events
          .filter((e) => e.project === project)
          .map((e) => [dates(e.at), esc(e.name), esc(actions[e.action] || e.action), esc(e.project)]),
      );
  }
}

function show(title: string, html: string, wide = false) {
  consoleID = "";
  modal.className = wide ? "wide" : "";
  modal.innerHTML = `<div class="dialogtitle"><h2>${esc(title)}</h2>${button("close", "关闭", "", "icon", "close")}</div>${html}`;
  if (!modal.open) modal.showModal();
}
const field = (title: string, name: string, defaultValue = "", type = "text") =>
  `<label>${title}<input required name="${name}" value="${esc(defaultValue)}" ${type === "text" ? 'maxlength="40" pattern="[a-zA-Z0-9][a-zA-Z0-9_\\-]{0,39}"' : 'type="number" min="1"'}></label>`;
const form = (name: string, children: string, submit: string) =>
  `<form id="${name}">${children}<div class="buttons">${button("close", "取消")}<button class="primary">${submit}</button></div></form>`;
function createInstance(image: string, neighbor?: VM) {
  const nets = Array.from(new Set(["default", ...items.map((d) => d.network)]));
  if (!images.length) {
    toast("请先在 ReefVirt 镜像目录里添加 .bin、.linux 或配对的 .x86 和 .initrd 镜像");
    return;
  }
  show(
    "创建实例",
    form(
      "instanceForm",
      `<p>项目 · ${esc(project)}</p>` +
        field("实例名称", "name") +
        `<label>启动镜像<select id="image" name="image">${options(images)}</select></label>
  <label>实例规格<select required id="flavor" name="flavor"></select></label>` +
        `<label>计算节点<select id="node" name="host"></select></label>` +
        field("虚拟网络", "network", neighbor?.network ?? "default").replace("<input", "<input list='nets'") +
        `<details id="cloudInit"><summary>初始化与启动（x86）</summary>
 <label>SSH 公钥<textarea name="sshKey" placeholder="ssh-ed25519 …"></textarea></label>
 <label>Cloud-init 用户数据<textarea name="userData" placeholder="#cloud-config"></textarea></label>
 <label>固件<select name="uefi"><option value="">BIOS</option><option value="yes">UEFI</option></select></label>
 </details><datalist id="nets">${options(nets)}</datalist>
  <small>同一项目和网络下，配置了共享交换网络的节点可以互通。仅运行你信任的镜像。</small>`,
      "创建并启动",
    ),
  );
  const source = $<HTMLSelectElement>("image"),
    node = $<HTMLSelectElement>("node");
  if (neighbor) {
    node.innerHTML = options([neighbor.host]);
    source.innerHTML = options(data.hosts.find((h) => h.name === neighbor.host)?.images ?? []);
    source.required = true;
    if (Array.from(source.options).some((o) => o.value === neighbor.image)) source.value = neighbor.image;
  }
  if (image) source.value = image;
  function choices() {
    $("cloudInit").hidden = !x86(source.value);
    $("flavor").innerHTML = data.flavors
      .filter((f) => f.name.endsWith(".x86") === x86(source.value))
      .map(
        (f) =>
          `<option value="${esc(f.name)}" ${f.memoryMiB === 64 ? "selected" : ""}>${esc(f.name)} · ${f.cpus} vCPU / ${f.memoryMiB} MiB 内存 / ${f.diskMiB} MiB 磁盘</option>`,
      )
      .join("");
    if (neighbor) return;
    const preferred = node.value;
    const hosts = data.hosts.filter((h) => h.online && h.images?.includes(source.value)).map((h) => h.name);
    node.innerHTML = '<option value="">自动调度</option>' + options(hosts);
    if (hosts.includes(preferred)) node.value = preferred;
  }
  source.addEventListener("change", choices);
  choices();
}

function details(d: VM) {
  const on = d.state === "running" || d.state === "paused";
  const attr = (label: string, value: string) => `<dt>${label}</dt><dd>${esc(value)}</dd>`;
  show(
    d.name,
    `<div class="details">${status(d.state)}<dl>${
      attr("实例 ID", d.id) +
      attr("创建时间", dates(d.created)) +
      attr("镜像", d.image) +
      attr(
        "自动恢复",
        d.autoRecover ? (d.desiredRunning ? "已启用 · 保持运行" : "已启用 · 已停机") : "已关闭",
      ) +
      attr("弹性 IP", d.ingress ? d.ingress.ip + " · " + d.ingress.group : "未绑定") +
      attr("处理器", d.cpus + " vCPU · " + (d.accelerator?.toUpperCase() ?? "RV32IMA")) +
      attr("宿主 / 网络", d.host + " / " + d.network) +
      attr("内存", d.memoryMiB + " MiB") +
      attr("磁盘", d.diskMiB + " MiB" + (d.snapshot ? " · 已有快照" : "")) +
      attr("CPU 用时", (d.cpuNs / 1e9).toFixed(2) + " s") +
      attr("发送 / 接收", d.txBytes + " B / " + d.rxBytes + " B")
    }</dl>
 ${d.error ? `<p class="error">${esc(d.error)}</p>` : ""}
 <div class="buttons">${button("console", "串口控制台", d.id, "primary", "terminal")}
 ${button(d.autoRecover ? "disable-recovery" : "enable-recovery", d.autoRecover ? "关闭自动恢复" : "启用自动恢复", d.id)} ${d.state === "running" && d.accelerator ? button("migrate", "在线迁移", d.id) : ""} ${(on ? [d.state === "paused" ? "resume" : "pause", ...(d.state === "running" && d.accelerator ? ["shutdown", "snapshot", ...(data.admin ? ["backup"] : [])] : []), "restart", "stop"] : ["start", ...(d.image.endsWith(".iso") ? ["eject"] : []), "snapshot", ...(d.snapshot ? ["restore", "discard-snapshot"] : []), "delete"]).map((a) => button(a, actions[a]!, d.id, ["delete", "stop", "discard-snapshot"].includes(a) ? "danger" : "")).join("")}</div>
 <small>运行中的 x86 实例可创建系统盘快照，恢复需关机。备份和快照均不含独立卷。</small></div>`,
  );
}
async function updateConsole() {
  const id = consoleID;
  if (!id) return;
  try {
    const r = await api<{ text: string }>(`instances/${id}/console`);
    if (consoleID !== id || !modal.open) return;
    const pre = $("output");
    const follow = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 36;
    const text = r.text.replace(/\x1b\[[\d;?]*[a-zA-Z]/g, "");
    if (text !== pre.textContent) {
      pre.textContent = text;
      if (follow) pre.scrollTop = pre.scrollHeight;
    }
  } catch (e) {
    if (consoleID === id) {
      consoleID = "";
      toast((e as Error).message);
    }
  }
}
function terminal(d: VM) {
  show(
    "串口控制台 · " + d.name,
    `<pre id="output"></pre><form id="serial"><input name="text" autocomplete="off" aria-label="串口输入" placeholder="输入命令，按 Enter 发送" maxlength="512"><button class="primary">发送</button></form>`,
    true,
  );
  consoleID = d.id;
  void updateConsole();
}
function go(p: string) {
  page = p;
  if (operational.includes(page)) table(pages[page]!, [], [], "正在加载…");
  search.value = "";
  filter.value = "";
  $("shell").classList.remove("open");
  draw();
}
function changeProject(name: string) {
  project = name;
  sessionStorage.setItem("shoal.project", name);
  items = data.instances.filter((d) => d.project === name);
  go("instances");
  void refresh();
}
function keyDialog(key: string) {
  show(
    "项目访问令牌",
    `<div class="details"><p>请立即保存。关闭后无法再次查看，重置会让旧令牌失效。</p><textarea readonly aria-label="访问令牌">${esc(key)}</textarea></div>`,
  );
}
async function act(op: string, id: string) {
  const d = items.find((v) => v.id === id);
  const isProject = ["remove", "rotate"].includes(op);
  if (!isProject && !d) throw Error("实例已变更，请刷新");
  const warnings: Record<string, string> = {
    delete: "这将同时永久删除磁盘和快照。",
    restore: "当前磁盘内容会被快照覆盖。",
    "discard-snapshot": "仅删除已保存的快照，保留当前磁盘并释放对应配额。",
    snapshot: "已有的快照将被覆盖。",
    remove: "仅能删除空项目，访问令牌会失效。",
    rotate: "旧访问令牌将立即失效。",
    stop: "未写入磁盘的数据会丢失。",
    restart: "未写入磁盘的数据会丢失。",
  };
  if (warnings[op] && !confirm(`确认${actions[op]}「${isProject ? id : d?.name}」？${warnings[op]}`)) return;
  const del = op === "delete" || op === "remove";
  const path = (isProject ? "projects/" : "instances/") + id + (del ? "" : "/" + op);
  if (["backup", "snapshot"].includes(op)) return enqueue(path);
  const result = await api<{ token?: string }>(path, del ? "DELETE" : "POST");
  modal.close();
  if (result.token) keyDialog(result.token);
  else toast(op === "shutdown" ? "已发送关机请求，请等待客机关闭" : actions[op] + "成功");
  await refresh();
}
async function safely(run: () => Promise<void>) {
  if (busy) return;
  busy = true;
  try {
    await run();
  } catch (e) {
    toast((e as Error).message);
  } finally {
    busy = false;
  }
}
document.addEventListener("click", (e) => {
  if (!(e.target as Element).closest("aside,[data-do=menu]")) $("shell").classList.remove("open");
  const el = (e.target as Element).closest<HTMLButtonElement>("button[data-do]");
  if (!el) return;
  const { do: op, id = "" } = el.dataset;
  const d = items.find((v) => v.id === id);
  switch (op) {
    case "menu":
      $("shell").classList.toggle("open");
      break;
    case "refresh":
      void refresh();
      break;
    case "logout":
      logout();
      location.reload();
      break;
    case "switch":
      changeProject(id);
      break;
    case "nav":
      go(id);
      break;
    case "close":
      modal.close();
      break;
    case "new":
      createInstance(id);
      break;
    case "neighbor":
      if (d) createInstance("", d);
      break;
    case "drain":
    case "activate":
    case "evacuate":
      if (
        confirm(
          op === "evacuate"
            ? "将逐台迁出可迁移实例。完成后请核对剩余实例和本地卷。"
            : "确认更改 " + id + " 的调度状态？",
        )
      )
        void safely(async () => {
          const path = "hosts/" + id + "/" + op;
          if (op === "evacuate") await enqueue(path);
          else await api(path, "POST");
          await refresh();
        });
      break;
    case "newUser":
      show(
        "添加项目用户",
        form(
          "userForm",
          field("用户名", "name") +
            '<label>角色<select name="role">' +
            options(["viewer", "compute", "operator"]) +
            "</select></label>" +
            field("有效天数（1 至 90）", "days", "1", "number"),
          "生成令牌",
        ),
      );
      break;
    case "newSubnet":
      show(
        "创建子网",
        form(
          "subnetForm",
          field("名称", "name") +
            field("VPC", "vpc", "default") +
            '<label>私有网段<input name="cidr" placeholder="10.20.0.0/24" required></label><label>网关（可选，用首个主机地址）<input name="gateway"></label><label>DNS（可选）<input name="dns"></label>',
          "创建",
        ),
      );
      break;
    case "resolveTask":
      if (confirm("核对实例归属？若实例不存在，将请求原节点阻止延迟创建，确认后释放地址。"))
        void safely(async () => {
          await api("tasks/" + id + "/reconcile", "POST");
          await refresh();
        });
      break;
    case "cancelJob":
    case "dropSubnet":
    case "dropUser": {
      const [path, msg] =
        op === "cancelJob"
          ? ["tasks/", "取消任务？已执行的操作仍需核对。"]
          : op === "dropUser"
            ? ["users/", "撤销用户的令牌？"]
            : ["subnets/" + project + "/", "删除子网？"];
      if (confirm(msg + " " + id))
        void safely(async () => {
          await api(path + id, "DELETE");
          await refresh();
        });
      break;
    }
    case "diskOps": {
      const v = volumes().find((x) => x.id === id);
      if (!v) break;
      const acts = v.movingTo
        ? ["cancel-move"]
        : v.snapshot
          ? ["clone"]
          : ["grow", "clone", "snapshot", "move"];
      const names: Record<string, string> = {
        grow: "扩容",
        clone: "克隆",
        snapshot: "只读快照",
        move: "交接到共享池节点",
        "cancel-move": "取消交接",
      };
      show(
        v.name + " · 卷管理",
        form(
          "diskOpsForm",
          '<input type="hidden" name="id" value="' +
            esc(id) +
            '"><label>操作<select id="diskAction" name="action">' +
            acts.map((a) => '<option value="' + a + '">' + names[a] + "</option>").join("") +
            '</select></label><div id="argument"></div>',
          "确认执行",
        ),
      );
      const choice = $<HTMLSelectElement>("diskAction");
      const change = () => {
        $("argument").innerHTML =
          choice.value === "grow"
            ? field("新容量（MiB）", "diskMiB", String(v.diskMiB + 1), "number") +
              "<small>扩容后还需在客机中扩展文件系统。</small>"
            : choice.value === "move"
              ? '<label>同一共享池的目标节点<select name="target" required>' +
                options(data.hosts.filter((h) => h.online && h.name !== v.host).map((h) => h.name)) +
                "</select></label>"
              : choice.value === "cancel-move"
                ? "请先核实卷仍在源节点。"
                : field("新卷名称", "name");
      };
      choice.onchange = change;
      change();
      break;
    }
    case "retryStack":
      show(
        "补建缺失成员或追加实例",
        form(
          "retryStackForm",
          '<input type="hidden" name="name" value="' +
            esc(id) +
            '"><label>原始节点模板 · JSON<textarea required rows="9" name="nodes"></textarea></label><small>保留已有成员，仅允许在原模板末尾追加。</small>',
          "提交模板",
        ),
      );
      break;
    case "newStack":
      show(
        "部署资源栈",
        form(
          "stackForm",
          field("资源栈名称", "name") +
            '<label>节点模板 · JSON<textarea name="nodes" required rows="9">' +
            esc(
              JSON.stringify(
                [{ name: "worker", count: 2, image: "harbor.bin", network: "default", flavor: "t1.small" }],
                null,
                2,
              ),
            ) +
            "</textarea></label><small>最多 16 台实例。部署中断时保留已创建的成员。</small>",
          "部署",
        ),
      );
      break;
    case "removeStack":
      if (confirm("永久删除资源栈 " + id + " 的全部成员和系统盘？请先关闭成员并解除挂载和关联。"))
        void safely(async () => {
          await api("stacks/" + project + "/" + id, "DELETE");
          await refresh();
        });
      break;
    case "newGroup":
      show(
        "创建安全组",
        form(
          "groupForm",
          field("名称", "name") +
            '<label>入站规则<textarea name="rules" rows="4" placeholder="tcp 18080 80&#10;udp 1053 53"></textarea></label><small>每行填写协议、宿主端口和客机端口，用空格分隔。允许 TCP 或 UDP，宿主端口从 1024 开始。最多 16 条，留空拒绝所有入站。规则对能到达弹性 IP 的所有来源生效。</small>',
          "创建",
        ),
      );
      break;
    case "allocate":
      void safely(async () => {
        await api("floating-ips", "POST", { project });
        await refresh();
      });
      break;
    case "dropGroup":
    case "release":
    case "unbind": {
      const del = op !== "unbind";
      if (
        !confirm(
          (op === "unbind"
            ? "解绑弹性 IP，停止新的转发连接"
            : op === "release"
              ? "释放弹性 IP " + id
              : "删除安全组 " + id) + "？",
        )
      )
        break;
      void safely(async () => {
        await api(
          op === "dropGroup"
            ? "security-groups/" + project + "/" + id
            : op === "release"
              ? "floating-ips/" + id
              : "instances/" + id + "/disassociate",
          del ? "DELETE" : "POST",
        );
        await refresh();
      });
      break;
    }
    case "bind": {
      const targets = items.filter((d) => x86(d.image) && !d.ingress);
      if (!targets.length || !groups().length) {
        toast("请先创建 x86 实例和安全组");
        break;
      }
      show(
        "绑定 " + id,
        form(
          "bindForm",
          '<input name="ip" type="hidden" value="' +
            esc(id) +
            '"><label>实例<select required name="vm">' +
            targets.map((d) => '<option value="' + esc(d.id) + '">' + esc(d.name) + "</option>").join("") +
            '</select></label><label>安全组<select required name="group">' +
            options(groups().map((g) => g.name)) +
            "</select></label><small>绑定后将立即转发放行端口。请确认客机第二张网卡已配置 10.0.2.15。</small>",
          "确认绑定",
        ),
      );
      break;
    }
    case "newVolume":
      show(
        "创建云硬盘",
        form(
          "volumeForm",
          field("硬盘名称", "name") +
            field("容量 (MiB，最多 2097152)", "diskMiB", "16", "number") +
            '<label>计算节点<select required name="host">' +
            options(data.hosts.filter((h) => h.online).map((h) => h.name)) +
            "</select></label>",
          "创建",
        ),
      );
      break;
    case "attach":
    case "detach":
    case "dropVolume": {
      const v = volumes().find((v) => v.id === id);
      if (!v) break;
      if (op === "attach") {
        const choices = items.filter(
          (d) =>
            d.host === v.host &&
            (["stopped", "error"].includes(d.state) || (d.state === "running" && x86(d.image))) &&
            volumes().filter((vol) => vol.attachedTo === d.id).length < (x86(d.image) ? 8 : 1),
        );
        if (!choices.length) {
          toast("该节点没有可用的磁盘插槽");
          break;
        }
        show(
          "挂载 " + v.name,
          form(
            "attachForm",
            '<input type="hidden" name="volume" value="' +
              esc(id) +
              '"><label>目标实例<select required name="instance">' +
              choices.map((d) => '<option value="' + esc(d.id) + '">' + esc(d.name) + "</option>").join("") +
              "</select></label>",
            "挂载",
          ),
        );
        break;
      }
      if (op === "dropVolume" && !confirm("永久删除硬盘 " + v.name + " 和全部数据？")) break;
      void safely(async () => {
        if (op === "detach") {
          const hot = items.find((d) => d.id === v.attachedTo)?.state === "running";
          if (hot && !confirm("请确认已在客机内卸载文件系统，再在线分离磁盘。")) return;
          await api("volumes/" + id + (hot ? "/hot-detach" : "/detach"), "POST", { instance: v.attachedTo });
        } else await api("volumes/" + id, "DELETE");
        await refresh();
      });
      break;
    }
    case "newFlavor":
      show(
        "新增 x86 规格",
        form(
          "flavorForm",
          field("规格名称（自动添加 .x86）", "name") +
            field("vCPU", "cpus", "2") +
            field("内存 MiB", "memoryMiB", "2048") +
            field("磁盘 MiB", "diskMiB", "20480"),
          "保存",
        ),
      );
      break;
    case "upload":
      show(
        "导入镜像",
        form(
          "imageForm",
          `<label>计算节点<select required name="node">${options(data.hosts.filter((h) => h.online).map((h) => h.name))}</select></label>
        <label>镜像文件<input required id="upload" type="file" accept=".bin,.linux,.x86,.initrd,.qcow2,.iso,.raw"></label>
        <small>可信系统盘（QCOW2、RAW）和 ISO 上限 64 GiB。内核和 initrd 分别限 64 MiB。镜像对该节点上的所有项目可见，不覆盖已有文件。</small>`,
          "导入",
        ),
      );
      break;
    case "migrate": {
      if (!d) break;
      const nodes = data.hosts.filter((h) => h.online && h.name !== d.host && h.images?.includes(d.image));
      if (!nodes.length) {
        toast("没有其他已上线且含相同镜像的节点");
        break;
      }
      if (volumes().some((v) => v.attachedTo === id)) {
        toast("请先关机卸载本地卷，再启动并迁移");
        break;
      }
      show(
        "在线迁移 " + d.name,
        form(
          "moveForm",
          `<input type="hidden" name="vm" value="${esc(id)}"><label>目标节点<select required name="host">${options(nodes.map((h) => h.name))}</select></label><small>仅支持同一文件系统上的同级节点。交接时会短暂停顿，已有连接可能中断。</small>`,
          "迁移",
        ),
      );
      break;
    }
    case "details":
      if (d) details(d);
      break;
    case "console":
      if (d) terminal(d);
      break;
    case "add":
      show(
        "创建项目",
        form(
          "projectForm",
          field("项目名称", "name") +
            field("实例上限", "limit", "8", "number") +
            field("内存配额 (MiB)", "memoryMiB", "512", "number") +
            field("存储配额 (MiB)", "storageMiB", "1024", "number"),
          "创建并生成令牌",
        ),
      );
      break;
    default:
      if (op) void safely(() => act(op, id));
  }
});
document.addEventListener("submit", (e) => {
  e.preventDefault();
  const form = e.target as HTMLFormElement;
  const b = Object.fromEntries(new FormData(form)) as Record<string, string>;
  void safely(async () => {
    switch (form.id) {
      case "auth":
        token = b.token!.trim();
        $("loginError").textContent = "";
        await refresh();
        form.reset();
        return;
      case "flavorForm":
        await api("flavors", "POST", {
          name: b.name + ".x86",
          cpus: Number(b.cpus),
          memoryMiB: Number(b.memoryMiB),
          diskMiB: Number(b.diskMiB),
        });
        modal.close();
        toast("规格已保存");
        break;
      case "imageForm": {
        const file = $<HTMLInputElement>("upload").files?.[0];
        if (
          !file ||
          file.size < 4 ||
          file.size > 64 * 1024 * 1024 * (/\.(raw|qcow2|iso)$/.test(file.name) ? 1024 : 1) ||
          !/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,80}\.(bin|linux|x86|initrd|qcow2|raw|iso)$/.test(file.name)
        )
          throw Error("请检查文件大小和名称。文件名可使用英文字母、数字、点、下划线和连字符。");
        const info = await api<{ sha256: string }>(`images/${b.node}/${file.name}`, "PUT", file);
        modal.close();
        toast("镜像已导入 · SHA-256 " + info.sha256.slice(0, 12) + "…");
        break;
      }
      case "groupForm": {
        const rules = b
          .rules!.trim()
          .split("\n")
          .filter((line) => line.trim())
          .map((line) => {
            const a = line.trim().split(/\s+/);
            if (
              a.length !== 3 ||
              !["tcp", "udp"].includes(a[0]!.toLowerCase()) ||
              !a.slice(1).every((n) => /^\d+$/.test(n) && Number(n) > 0 && Number(n) <= 65535) ||
              Number(a[1]) < 1024
            )
              throw Error("请按示例填写规则，如 tcp 18080 80");
            return { protocol: a[0]!.toLowerCase(), port: Number(a[1]), guestPort: Number(a[2]) };
          });
        await api("security-groups", "POST", { project, name: b.name, rules });
        modal.close();
        break;
      }
      case "bindForm":
        await api("instances/" + b.vm + "/associate", "POST", { ip: b.ip, group: b.group });
        modal.close();
        break;
      case "diskOpsForm": {
        const { id, action, ...arg } = b;
        await api(
          "volumes/" + id + "/" + action,
          "POST",
          arg.diskMiB ? { diskMiB: Number(arg.diskMiB) } : arg,
        );
        modal.close();
        break;
      }
      case "userForm": {
        const result = await api<{ token: string }>("users", "POST", {
          project,
          name: b.name,
          role: b.role,
          expires: Math.floor(Date.now() / 1000) + Number(b.days) * 86400,
        });
        keyDialog(result.token);
        break;
      }
      case "subnetForm":
        await api("subnets", "POST", { project, ...b });
        modal.close();
        break;
      case "retryStackForm":
        await api("stacks/" + project + "/" + b.name, "PUT", {
          project,
          name: b.name,
          nodes: JSON.parse(b.nodes!),
        });
        modal.close();
        break;
      case "stackForm":
        await api("stacks", "POST", { project, name: b.name, nodes: JSON.parse(b.nodes!) });
        modal.close();
        toast("资源栈已部署");
        break;
      case "volumeForm":
        await api("volumes", "POST", { project, ...b, diskMiB: Number(b.diskMiB) });
        modal.close();
        break;
      case "attachForm":
        await api(
          "volumes/" +
            b.volume +
            (items.find((d) => d.id === b.instance)?.state === "running" ? "/hot-attach" : "/attach"),
          "POST",
          { instance: b.instance },
        );
        modal.close();
        break;
      case "moveForm":
        await enqueue("instances/" + b.vm + "/migrate", { host: b.host });
        break;
      case "instanceForm":
        const { sshKey, userData, uefi, ...common } = b;
        await enqueue("instances", {
          project,
          ...common,
          ...(x86(b.image!) ? { sshKey: sshKey?.trim(), userData, uefi: uefi === "yes" } : {}),
        });

        break;
      case "serial":
        await api(`instances/${consoleID}/console`, "POST", { text: b.text + "\r" });
        form.reset();
        return;
      case "projectForm": {
        const r = await api<{ token: string }>("projects", "POST", {
          name: b.name,
          limit: Number(b.limit),
          memoryMiB: Number(b.memoryMiB),
          storageMiB: Number(b.storageMiB),
        });
        keyDialog(r.token);
        break;
      }
    }
    await refresh();
  });
});
modal.addEventListener("close", () => {
  consoleID = "";
});
search.addEventListener("input", renderTable);
filter.addEventListener("change", renderTable);
select.addEventListener("change", () => changeProject(select.value));
for (const [action, name] of Object.entries({ logout: "logout", refresh: "reload", menu: "menu" })) {
  document.querySelector(`[data-do="${action}"]`)!.innerHTML = icon(name);
}
search.parentElement!.insertAdjacentHTML("afterbegin", icon("search"));
$("tide").innerHTML = Array.from(
  { length: 48 },
  (_, i) => `<path d="M-30 ${315 + i * 6} C 220 ${140 + i * 4}, 350 ${640 + i}, 710 ${100 + i * 10}" />`,
).join("");
if (token) void refresh();
else logout();
setInterval(() => {
  if (token && !document.hidden && !busy && !modal.open) void refresh();
}, 5000);
setInterval(() => {
  if (consoleID && !document.hidden) void updateConsole();
}, 850);
