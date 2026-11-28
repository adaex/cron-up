// 分钟级 cron 解析与下一次触发计算。字段全是别的程序写的，畸形表达式在
// 边界处返回 null/不可满足，绝不抛进巡检循环。

import {
  SEARCH_DAYS,
  DISPLAY_SEARCH_DAYS,
  CC_JITTER,
  TAIL_WINDOW_DAYS,
  AUTO_MIN_ID_TARGET_DELAY_MS,
} from './constants.mjs';
import { isDecInt } from './internals.mjs';

const MS_DAY = 86400_000;
const MS_MINUTE = 60_000;

// 严格十进制安全整数（isDecInt 的谓词见 internals）：parseInt("5x") 会
// 静默返回 5；达到 2^53 后 v+=1 不再改变数值，区间循环会永久挂住。
function strictInt(s) {
  if (!isDecInt(s)) throw new Error(`不是整数：${s}`);
  const n = parseInt(s, 10);
  if (!Number.isSafeInteger(n)) throw new Error(`整数超出安全范围：${s}`);
  return n;
}

// 解析一个 cron 字段为它命名的合法值域集合。
// 越界值丢弃而非报错：typo "99" 读作「该字段不匹配任何值」（由
// satisfiable 浮出），而不是炸掉解析或静默匹配到不该匹配的分钟。
export function parseCronField(expr, lo, hi) {
  const values = new Set();
  for (const token of expr.split(',')) {
    let rng;
    let step;
    const slash = token.indexOf('/');
    if (slash >= 0) {
      rng = token.slice(0, slash);
      step = strictInt(token.slice(slash + 1));
      // 步进必须显式卡正数：strictInt 接受负号，0 让步进循环原地打转、
      // 负数让 v+=step 递减、v<=end 恒真——两者都是永不退出的死循环，
      // 而一个含 "/-5" 的任务文件就能挂死整轮巡检。拒绝后由
      // parseCronOrNone 读作「cron 无效」。
      if (!(step > 0)) throw new Error('cron 步进必须是正整数');
    } else {
      rng = token;
      step = 1;
    }
    let start;
    let end;
    if (rng === '*') {
      start = lo;
      end = hi;
    } else if (rng.includes('-')) {
      const bounds = rng.split('-');
      if (bounds.length !== 2) throw new Error(`cron 区间格式无效：${rng}`);
      const [a, b] = bounds;
      start = strictInt(a);
      end = strictInt(b);
    } else {
      start = end = strictInt(rng);
      if (slash >= 0) end = hi; // vixie："5/10" 表示 5,15,25,… 直到 hi
    }
    if (start > end || end < lo || start > hi) continue;
    // 只迭代合法值域内的至多 hi-lo+1 个值。起点低于 lo 时用步进算出
    // 首个候选，不能直接钳到 lo，否则 0-20/3 在 lo=1 时会从 3,6,…
    // 变成 1,4,…；终点直接钳到 hi，超大区间不会拖死整轮巡检。
    const first = start < lo
      ? start + Math.ceil((lo - start) / step) * step
      : start;
    if (!Number.isSafeInteger(first)) continue;
    const last = Math.min(end, hi);
    for (let v = first; v <= last; v += step) values.add(v);
  }
  return values;
}

export class Cron {
  constructor(expr) {
    if (typeof expr !== 'string') throw new Error('cron 表达式必须是字符串');
    const parts = expr.trim().split(/\s+/); // 折叠任意空白
    if (parts.length !== 5) throw new Error(`cron 字段数应为 5：${expr}`);
    const [m, h, dom, mon, dow] = parts;
    this.minutes = parseCronField(m, 0, 59);
    this.hours = parseCronField(h, 0, 23);
    this.doms = parseCronField(dom, 1, 31);
    this.months = parseCronField(mon, 1, 12);
    // 先在 0..7 范围解析（0 和 7 都表示周日）再折叠。折叠必须发生在集合
    // 展开之后：文本上把 "7" 替成 "0" 会把正常区间 "1-7" 变成反向的
    // "1-0"，解析为空集后任务静默永不触发。
    this.dows = new Set([...parseCronField(dow, 0, 7)].map((v) => v % 7));
    this.domRestricted = dom !== '*';
    this.dowRestricted = dow !== '*';
    // 每字段非空只是必要条件（2 月 30 日依旧永不匹配）；这个标记只识别
    // 任何一分钟都不可能匹配的表达式，它们值得一句响亮的「cron 无效」，
    // 而不是看起来像「没有安排」。
    this.satisfiable = Boolean(
      this.minutes.size && this.hours.size && this.doms.size
        && this.months.size && this.dows.size,
    );
  }

  // Date 的 getDay() 本身就是周日=0，与 cron 同构，无需额外换算。
  matches(t) {
    if (!this.minutes.has(t.getMinutes()) || !this.hours.has(t.getHours())) {
      return false;
    }
    if (!this.months.has(t.getMonth() + 1)) return false;
    if (this.domRestricted && this.dowRestricted) {
      // DoM 与 DoW 同时受限时是 vixie 的 OR 语义：命中其一即可。
      return this.doms.has(t.getDate()) || this.dows.has(t.getDay());
    }
    return this.doms.has(t.getDate()) && this.dows.has(t.getDay());
  }

  // 严格晚于 after 的下一次触发；withinDays 内没有则 null。不可满足的表达
  // 式也返回 null。
  nextAfter(after, withinDays = SEARCH_DAYS) {
    if (!this.satisfiable) return null;
    const t = new Date(after.getTime());
    t.setSeconds(0, 0);
    t.setMinutes(t.getMinutes() + 1);
    const deadline = after.getTime() + withinDays * MS_DAY;
    while (t.getTime() <= deadline) {
      // 日历快进：跳过不可能匹配的整月、整小时，再逐分钟扫描。跳过的都
      // 是 matches 会拒绝的时刻，结果与朴素扫描完全一致；一年窗口从约
      // 5·10⁵ 次迭代降到 ~10⁴，DISPLAY_SEARCH_DAYS 因此可行。
      if (!this.months.has(t.getMonth() + 1)) {
        t.setTime(new Date(t.getFullYear(), t.getMonth() + 1, 1).getTime());
        continue;
      }
      if (!this.hours.has(t.getHours())) {
        t.setHours(t.getHours() + 1, 0, 0, 0);
        continue;
      }
      if (this.matches(t)) return t;
      t.setMinutes(t.getMinutes() + 1);
    }
    return null;
  }

  // 不晚于 t 所在分钟的最近一次匹配（含当前分钟）；withinDays 天前还没有
  // 则 null。与 nextAfter 对称做整月/整小时快进，366 天窗口也便宜。用于
  // 判断「现在是否落在某次触发的投递延迟尾窗里」。
  prevAtOrBefore(t, withinDays) {
    if (!this.satisfiable) return null;
    const cur = new Date(t.getTime());
    cur.setSeconds(0, 0);
    const deadline = cur.getTime() - withinDays * MS_DAY;
    while (cur.getTime() >= deadline) {
      if (!this.months.has(cur.getMonth() + 1)) {
        // 退到上个月最后一分钟：置本月 1 号 00:00 再退 1 分钟。
        cur.setDate(1);
        cur.setHours(0, 0, 0, 0);
        cur.setMinutes(cur.getMinutes() - 1);
        continue;
      }
      if (!this.hours.has(cur.getHours())) {
        // 退到严格更早的最近匹配小时的 59 分；当天已无更早匹配则落到前一
        // 天的最大匹配小时（小时集合每天相同，satisfiable 保证其非空）。
        let h = cur.getHours() - 1;
        while (h >= 0 && !this.hours.has(h)) h -= 1;
        if (h < 0) {
          const maxH = Math.max(...this.hours);
          cur.setDate(cur.getDate() - 1);
          cur.setHours(maxH, 59, 0, 0);
        } else {
          cur.setHours(h, 59, 0, 0);
        }
        continue;
      }
      if (this.matches(cur)) return cur;
      cur.setMinutes(cur.getMinutes() - 1);
    }
    return null;
  }
}

// CronCreate 产生的一次性任务形状像 'M H DoM Mon *'，作为没有 recurring
// 标志时的兜底识别法。
function cronLooksOneshot(expr) {
  const parts = expr.trim().split(/\s+/);
  return parts.length === 5 && parts[4] === '*'
    && parts.slice(0, 4).every((p) => /^\d+$/.test(p));
}

export function taskIsOneshot(task) {
  // 调度器会写显式 recurring 标志，优先信它；手写任务文件才退回形状识别。
  if ('recurring' in task) return !Boolean(task.recurring);
  try {
    return cronLooksOneshot(task.cron);
  } catch {
    return false;
  }
}

// 解析 cron；任何畸形都返回 null，不把异常抛给调用方。展示页与巡检共用
// 这一个入口，两边不必各自抄一遍异常元组。
export function parseCronOrNone(expr) {
  try {
    return new Cron(expr);
  } catch {
    return null;
  }
}

function createdAtDate(task) {
  const v = task.createdAt;
  if (!v || typeof v !== 'number') return null;
  const d = new Date(v); // 字段是毫秒时间戳
  return Number.isFinite(d.getTime()) ? d : null;
}

// 一次性任务创建后的首个已到落点；Claude 的错过判定与 Codex 的待投判定共用，
// 避免创建时间边界和远跨度搜索规则在两处漂移。
function firstOneShotSlot(cron, task, now) {
  const created = createdAtDate(task);
  if (!created) return null;
  // 从创建时间向前搜到当前：要找的就是 created..now 之间的第一个触发点，
  // 不封顶——远跨度或陈年一次性任务同样只算一次日历快进搜索。
  const span = Math.floor((now.getTime() - created.getTime()) / MS_DAY) + 1;
  const first = cron.nextAfter(new Date(created.getTime() - MS_MINUTE), span);
  return first !== null && first.getTime() <= now.getTime() ? first : null;
}

// 此刻是否已需要会话：一次性任务错过待补，或周期任务处在落点之后、抖动
// 投递之前的尾窗。不带任何前瞻——display 的「已错过」判定也按这个口径，
// 未来落点子句不属于这里。
function wantedNow(cron, task, now) {
  // 首次触发已过却仍在文件里：一次性任务意味着没有 REPL 运行时被错过
  // （重启/睡眠）。原生机制会在会话启动时补执行一次再删除它。
  if (taskIsOneshot(task)) return firstOneShotSlot(cron, task, now) !== null;
  // 周期任务：投递不是在落点，而是落点 + 按 id 确定的抖动（每日任务通常
  // 30 分）。落点已过、抖动投递时刻未到的这段「投递尾窗」里会话仍必须在
  // 场——不能按「下一次未来落点」提前换代，让本次触发漏跑。机制与窗口口径
  // 见 recurringTailWindow。
  return recurringTailWindow(cron, task.id, now) !== null;
}

// leadMs 前瞻窗口内（含此刻）是否需要会话。leadMs 必须为正的前瞻量；
// 传 0 时等价 wantedNow（「此刻」没有窗口，网格提前量也不成立），问此
// 刻口径请直接用 wantedNow。一次性任务在 :00/:30 网格落点最多提前
// oneShotMaxMs 投递：前瞻窗口的前沿罩到
// 最早投递时刻，否则约一成相位带在提前量内没有任何巡检点；非网格落点
// 本不提前，保守同口径只是多等 90 秒，无损。周期任务的抖动在落点之
// 后，未来子句不前推，尾窗交给 wantedNow。
function wantedWithin(cron, task, now, leadMs) {
  if (leadMs > 0) {
    const nxt = cron.nextAfter(now);
    const lookahead = taskIsOneshot(task)
      ? leadMs + CC_JITTER.oneShotMaxMs
      : leadMs;
    if (nxt && nxt.getTime() <= now.getTime() + lookahead) return true;
  }
  return wantedNow(cron, task, now);
}

// 任务是否需要已预热的会话。任务字段全是别的程序写的，畸形条目读作「不
// 需要」，绝不能让一个坏条目中断整轮巡检。
export function taskWanted(task, now, leadMs) {
  const cron = parseCronOrNone(task?.cron);
  return cron !== null && wantedWithin(cron, task, now, leadMs);
}

// Codex 由 cron-up 在巡检中直接投递，不使用 Claude 的提前窗口或 ID 抖动。
// 周期任务只取本轮新到的最近落点：previousNow 所在分钟仍算本轮，允许同分钟
// 的下一轮巡检补做启动失败重试；更早落点不因刚切换执行器而突然补投。首轮没
// 有 previousNow 时只接受当前分钟。一次性任务沿用创建后的首个落点，由状态里
// 的 deliveredSlot 去重，因此休眠后仍可补投。
export function codexDeliverySlot(task, now, previousNow = null) {
  const cron = parseCronOrNone(task?.cron);
  if (cron === null) return null;
  if (taskIsOneshot(task)) return firstOneShotSlot(cron, task, now);
  const latest = cron.prevAtOrBefore(now, TAIL_WINDOW_DAYS);
  if (latest === null) return null;
  const baseline = previousNow instanceof Date
    && Number.isFinite(previousNow.getTime()) ? previousNow : now;
  const minute = new Date(baseline.getTime());
  minute.setSeconds(0, 0);
  return latest.getTime() >= minute.getTime() ? latest : null;
}

// 周期任务在指定毫秒时刻之后的下一次预热起点。严格取该时刻之后的下一个
// 落点，再减前瞻量；是否已经形成独立预热间隙由生命周期调用方判断。
// 一次性任务没有下一代，非法时间、cron 或搜索窗内无后续落点都返回
// Infinity，调用方不会据此安排换代。
export function nextWarmupAfterMs(
  task, afterMs, leadMs, withinDays = TAIL_WINDOW_DAYS,
) {
  if (taskIsOneshot(task) || !Number.isFinite(afterMs)) return Infinity;
  const cron = parseCronOrNone(task?.cron);
  if (cron === null) return Infinity;
  const nextSlot = cron.nextAfter(new Date(afterMs), withinDays);
  return nextSlot === null ? Infinity : nextSlot.getTime() - leadMs;
}

// 两个口径供展示视图复用（同一个已解析 cron 顺带回答巡检问题）。
export { wantedNow, wantedWithin };

// ---- Claude Code 投递抖动（仅用于内部预热窗口）----
// 复刻 v2.1.285 内部的 M()：任务 id 前 8 位十六进制除以 2^32，得 [0,1) 的
// 固定哈希——同一任务每次触发的抖动完全相同，不是随机数。id 缺失或前 8
// 位都不是十六进制时 parseInt 得 NaN，上游回退 0；任务文件由别的程序书
// 写，这里同样永不抛。
export function taskIdHash(taskId) {
  if (typeof taskId !== 'string') return 0;
  const n = parseInt(taskId.slice(0, 8), 16) / 2 ** 32;
  return Number.isFinite(n) ? n : 0;
}

// 可保留的最大 id：即使相邻落点隔着尾窗所覆盖的最长周期（含 2 月 29 日
// 任务的 8 年间隔），延迟也不超过目标值。与正向延迟公式放在同一调度层，
// 任务文件层只负责分配空号，不复制上游哈希与周期的关系。
export function minTaskIdMaxN() {
  return Math.floor(
    AUTO_MIN_ID_TARGET_DELAY_MS
      / (CC_JITTER.recurringFrac * TAIL_WINDOW_DAYS * MS_DAY) * 2 ** 32);
}

// 用户展示只看 cron 设定落点，不展示不可靠的秒级预测。周期任务若正处延迟
// 投递尾窗，仍显示这次待投递的上一落点，避免把界面跳到下一个周期；一次性
// 任务直接显示下一落点。cron 须已解析且 satisfiable。
export function displaySlot(cron, task, now, withinDays = DISPLAY_SEARCH_DAYS) {
  if (!taskIsOneshot(task)) {
    const tail = recurringTailWindow(cron, task?.id, now);
    if (tail !== null) return tail[0];
  }
  return cron.nextAfter(now, withinDays);
}

// 周期任务从某个落点起的投递延迟（ms）：hash(id)·frac·周期，封顶 30 分。
// slot 后取不到下一落点（窗口边缘、不可满足）时返回 0。
function recurringDelayMs(cron, slot, taskId, withinDays) {
  const next = cron.nextAfter(new Date(slot.getTime()), withinDays);
  if (next === null) return 0;
  const period = next.getTime() - slot.getTime();
  return Math.min(
    taskIdHash(taskId) * CC_JITTER.recurringFrac * period,
    CC_JITTER.recurringCapMs,
  );
}

// 周期任务的「投递尾窗」判定：上一落点已过、按 id 算的延迟投递时刻未
// 到。返回 [落点, 投递时刻 ms]；不在尾窗、找不到上一或下一落点返回
// null。wanted（会话需求判定）与 displaySlot（展示落点）共用这一口径，两边不会
// 各说各话；窗口取 TAIL_WINDOW_DAYS，理由见 constants。
function recurringTailWindow(cron, taskId, now) {
  const prev = cron.prevAtOrBefore(now, TAIL_WINDOW_DAYS);
  if (prev === null) return null;
  const fireMs = prev.getTime()
    + recurringDelayMs(cron, prev, taskId, TAIL_WINDOW_DAYS);
  if (now.getTime() >= fireMs) return null;
  return [prev, fireMs];
}
