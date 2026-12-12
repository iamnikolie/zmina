import { lang, tr } from "./i18n";

// Only local diagnostic templates are translated. Card titles and model replies stay intact.
const labels: Record<string, string> = {
  "No current crew data. Refresh before drawing conclusions.": "Нет свежих данных о командах. Обновите сводку.",
  "No crews in this view. Check the organization selector.": "В этом разделе нет команд. Проверьте выбранную организацию.",
  "This card is no longer available in the current view. Close it and refresh the board.": "Карточка больше недоступна. Закройте её и обновите доску.",
  "Session": "Сеанс", "Request": "Запрос", "Check": "Проверка", "Result": "Результат",
  "Current status unavailable": "Текущее состояние неизвестно",
  "Refresh the crew before acting on its last known state.": "Обновите данные команды перед принятием решения.",
  "Check this node before drawing conclusions about its crews.": "Проверьте состояние узла.",
  "No recent heartbeat": "Нет свежего сигнала от команды",
  "Check whether this crew’s ticker is running. It has no heartbeat in the last hour.": "Проверьте, работает ли таймер команды. Уже час нет сигнала.",
  "Reminder delivery pending or failed": "Доставка напоминания не подтверждена",
  "Check the reminder’s delivery status before sending it again.": "Проверьте доставку перед повторной отправкой.",
  "Open Todo to see the question and the available choices.": "Откройте «Дела», чтобы увидеть вопрос и варианты ответа.",
  "A check is ready for review in Todo.": "В разделе «Дела» есть новая проверка.",
  "Work is waiting for your review in Todo.": "Чтобы продолжить, нужна ваша проверка в разделе «Дела».",
  "Work is waiting for your answer in Todo.": "Работа остановилась в ожидании вашего ответа в разделе «Дела».",
  "Unread result. No decision is requested.": "Непрочитанный результат. Решение не требуется.",
  "Closed today.": "Закрыто сегодня.", "In progress.": "В работе.",
  "Queued. No blocker is recorded.": "В очереди. Препятствий не указано.",
  "Waiting for a role or person.": "Ожидает исполнителя.", "Waiting for a scheduled date.": "Ожидает назначенной даты.",
  "Parked for later.": "Отложено.", "Waiting for an external dependency.": "Ожидает внешнюю зависимость.",
  "Waiting on the owner.": "Ждёт вас.", "Waiting for another work item.": "Ожидает завершения другой задачи.",
  "Waiting for plan capacity.": "Ждёт восстановления лимита.", "Agreed evidence is missing. Open the work to check what is required.": "Не хватает подтверждения. Подробности в задаче.",
  "Already answered. The team has the next move.": "Ответ уже дан. Дальше действует команда.",
  "Incomplete records. Check unreadable tasks, works and questions before closing.": "Записи неполные. Перед закрытием проверьте недоступные задачи и вопросы.",
  "Ready to close on the next sweep.": "Можно закрыть при следующей проверке.",
  "No active step. Check whether to add a step or close the work.": "Нет активного шага. Проверьте, нужен ли новый шаг или пора закрыть работу.",
  "A question is open on the role’s screen. Review it before continuing.": "На экране агента есть вопрос. Проверьте его перед продолжением.",
  "Delivery needs verification": "Нужно проверить доставку", "Message delivery failed": "Ошибка доставки",
  "Role needs attention": "Роль требует внимания", "Check this role’s availability and last session in People.": "Проверьте доступность и последний сеанс в разделе «Люди».",
  "Automatic delivery paused": "Автоматическая доставка приостановлена", "Plan usage reached its threshold.": "Достигнут порог использования плана.",
  "Queued messages": "Сообщения в очереди", "No active session": "Нет активного сеанса",
  "An idle role can be down by design.": "Свободный агент может быть отключён намеренно.",
  "Usage limit reported": "Достигнут лимит", "The last turn reported a limit. Check the reset time before retrying.": "Перед повтором проверьте время сброса лимита.",
  "Account issue reported": "Проблема с учётной записью", "Check the provider account and model availability.": "Проверьте учётную запись провайдера и доступность модели.",
  "Long turn": "Долгий ответ", "Busy beyond the crew’s threshold. Check progress before intervening.": "Превышено обычное время работы. Проверьте прогресс.",
  "Idle": "Свободен", "The role is up and ready for work.": "Агент доступен и готов к работе.",
  "Working": "В работе", "The session is active.": "Сеанс активен.",
  "Session status unavailable": "Состояние сеанса неизвестно", "Check the latest session in People.": "Проверьте последний сеанс в разделе «Люди».",
};

export function overview(text: string) {
  const summary = text.split("\n")[0];
  if (lang !== "ru") return summary;
  return (labels[summary] || summary)
    .replace(/^(\d+) requests? for you · (\d+) checks? · (\d+) in progress · (\d+) queued\./, "Запросы $1 · Проверки $2 · В работе $3 · В очереди $4.")
    .replace(" Some crews could not be verified. Counts exclude them.", " Команды без свежих данных исключены.");
}

export function factDetail(text: string) {
  if (lang !== "ru") return text;
  if (text.startsWith("No current reading from ")) return "Нет данных от " + text.slice(24);
  let translated = text;
  for (const [source, target] of Object.entries(labels)) {
    if (source.endsWith(".") || text === source) translated = translated.replace(source, target);
  }
  return translated
    .replace(/(\d+) linked items?\./, "Связано задач — $1.")
    .replace(/(\d+) of (\d+) steps and parts done\./, "Готово шагов и частей — $1 из $2.")
    .replace(/Board timestamp (\d+)([mhd]) ago\./, (_, n, unit) => "Отметка на доске " + n + tr(unit) + " назад.")
    .replace(/Busy for (\d+)([mhd])\. Check recent progress before intervening\./, (_, n, unit) => "В работе " + n + tr(unit) + ". Проверьте прогресс.")
    .replace(/(\d+) messages? may already have arrived. Check the recipient’s conversation before retrying\./, "Возможно, уже доставлено сообщений — $1. Перед повтором проверьте чат получателя.")
    .replace(/(\d+) failed messages?\. Check the role’s delivery queue\./, "Сообщений с ошибкой — $1. Проверьте очередь доставки.")
    .replace(/(\d+) messages? in the role’s inbox\./, "Во входящих — $1.")
    .replace("This holds up ", "Ждёт ответа — ").replace("Delivery hold until ", "Пауза до ");
}
