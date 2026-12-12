import { lang, tr } from "./i18n";

// Never send arbitrary page text to the model. The selected control gets a
// local explanation, plus an editable question containing only a known label.
const topics: Record<string, [string, string]> = {
  Board: ["Start with the highlighted question, then check active work and queue reasons.", "Начните с выделенного вопроса, затем проверьте работу и причины ожидания."],
  Todo: ["The badge counts requests and checks. Unread results appear when both are clear.", "На счётчике запросы и проверки. Когда их нет, видны непрочитанные результаты."],
  People: ["Open a team, then an agent to see activity, current work and costs.", "Откройте команду и агента, чтобы увидеть активность, текущие задачи и расходы."],
  Docs: ["Choose a document to read its revisions. This overview does not read document contents.", "Откройте документ, чтобы увидеть версии. Содержимое документов в сводку не попадает."],
  Workspace: ["Open Chat for messages or Terminal for a live session. Split keeps two roles in view.", "Для сообщений выберите чат, для работы с сеансом — терминал. Вторая панель позволяет видеть две роли сразу."],
  "My session": ["Your own command line can take actions. Hiding it leaves the session running.", "В вашем сеансе можно выполнять действия. Если скрыть панель, сеанс продолжит работать."],
  Chat: ["Messages go to the named role and team. Check the recipient above the composer.", "Сообщения получает указанная роль в выбранной команде. Адресат показан над полем ввода."],
  Terminal: ["Input goes to the selected role’s live terminal.", "Ввод отправляется в активный терминал выбранной роли."],
  "Ask Zmina": ["This conversation is read only. Only Send requests a model response.", "Здесь можно только узнать состояние. Вызов модели происходит при отправке вопроса."],
  Requests: ["These items need a decision. A recommended option accepts the displayed proposal.", "Здесь нужно решение. Нажатие на рекомендацию подтверждает показанное предложение."],
  Checks: ["Review the work before marking it done.", "Проверьте работу перед тем, как отметить её выполненной."],
  Results: ["Read receipts do not require a decision.", "Уведомления о результатах не требуют решения."],
  Filters: ["Project applies to every column. Wait reason applies to the queue only.", "Проект действует на все колонки. Причина ожидания — только на очередь."],
  Organization: ["Switching teams changes the visible scope and clears this conversation.", "При смене организации меняется область просмотра и очищается этот диалог."],
  "Search and commands": ["Press ⌘K or Ctrl+K to find tasks, agents, documents and actions.", "Нажмите ⌘K или Ctrl+K для поиска задач, агентов, документов и действий."],
  "Work history": ["Earlier steps follow the current step. Open an entry to review what happened.", "После текущего шага идёт история. Откройте запись, чтобы увидеть подробности."],
  "Focus for 5 minutes": ["A timed review of the highest priority requests. Nothing is answered automatically.", "Пять минут на самые важные запросы. Автоматических ответов нет."],
  Menu: ["Choose the interface language or open Settings for explanation language and budget.", "Здесь можно выбрать язык интерфейса и открыть настройки языка и бюджета пояснений."],
  Split: ["Show two panes. Closing a split keeps the tabs together.", "Откроется вторая панель. При объединении вкладки сохранятся."],
};
const related: Record<string, string> = { "Mark as seen": "Results", "Mark done": "Checks", "Answer": "Requests", "Settings": "Menu" };

export function pickedTopic(el: Element, fallback: string) {
  const target = el.closest("button, a, select, [aria-label], [data-topic]");
  const labels = [target?.getAttribute("aria-label"), target?.getAttribute("data-topic"),
    target?.firstChild?.nodeValue?.trim(), target?.firstElementChild?.firstChild?.nodeValue?.trim()];
  if (labels.includes(tr("Search and commands") + " ⌘K")) return "Search and commands";
  return [...Object.keys(topics), ...Object.keys(related)].find(n => labels.includes(tr(n))) || fallback;
}

export function tip(topic: string) {
  const key = related[topic] || topic;
  return topics[key]?.[lang === "ru" ? 1 : 0];
}
