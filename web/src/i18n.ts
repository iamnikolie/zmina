import { board } from "./board.ru";
import { flow } from "./flow.ru";
import { workspace } from "./workspace.ru";

// UI language belongs to this browser. Model explanations use the separate owner setting.
function language() {
  try { return localStorage.getItem("zmina.ui.lang") === "ru" ? "ru" : "en"; } catch { return "en"; }
}
export const lang = language();
document.documentElement.lang = lang;
export function changeLanguage(value: string) {
  try {
    localStorage.setItem("zmina.ui.lang", value);
    location.reload();
  } catch { return false; }
  return true;
}

const messages: Record<string, string> = {
  ...board, ...flow, ...workspace,
  "Open": "Открыть", "family": "группа",
  "Could not update documents.": "Не удалось обновить документы.", "Retry": "Повторить",
  "Activity or cost unavailable. Retrying…": "Не удалось обновить активность или расходы. Повторяем…",
  "Who is waiting?": "Кто ждёт?", "All": "Все",
  "Board": "Доска", "Todo": "Дела", "People": "Люди", "Docs": "Документы", "Workspace": "Рабочая зона",
  "View": "Раздел", "My session": "Мой сеанс", "Session": "Сеанс", "Organization": "Организация", "All teams": "Все команды",
  "Menu": "Меню", "Filters": "Фильтры", "Close": "Закрыть", "Close (Esc)": "Закрыть (Esc)", "Cancel": "Отмена",
  "Board filters": "Фильтры доски", "View settings": "Настройки раздела", "Interface language": "Язык интерфейса",
  "Settings": "Настройки", "Settings ·": "Настройки ·", "Reload": "Обновить", "Reload new version": "Загрузить новую версию",
  "Couldn’t save the language in this browser.": "Не удалось сохранить язык в этом браузере.",
  "Connection lost. Reconnecting…": "Нет связи. Подключаемся…", "live": "на связи", "reading crews": "загрузка команд",
  "Select an element to ask about it": "Выберите элемент, о котором хотите спросить", "Resize session": "Ширина сеанса",
  "Search and commands": "Поиск и команды", "Search and commands (⌘K / Ctrl+K)": "Поиск и команды (⌘K / Ctrl+K)",
  "Search tasks, agents, docs or commands": "Поиск и команды",
  "Command": "Команда", "Task": "Задача", "Agent": "Агент", "Document": "Документ", "· Documents unavailable": "· Документы недоступны",
  "No matches. Try a role, task ID or document name.": "Совпадений нет. Введите роль, номер задачи или название документа.",
  "Ask Zmina": "Спросить Zmina", "Ask about an element": "Спросить об элементе", "Ask": "Вопрос",
  "Until morning": "До утра", "Since last visit": "С прошлого визита", "Overview": "Обзор",
  "Can I leave this until morning?": "Можно оставить всё до утра?",
  "Reading current status…": "Проверяю состояние…", "Not enough current data to tell.": "Не хватает свежих данных для вывода.",
  "Review these signals before leaving.": "Перед уходом стоит проверить эти пункты.",
  "No immediate blockers in the current snapshot.": "Сейчас явных препятствий нет.",
  "Teams checked": "Проверено команд", "Signals": "Требуют внимания", "Showing the highest priorities": "Показаны самые важные",
  "Current conditions only. Future limits and deadlines may change.": "Это оценка на текущий момент. Лимиты и сроки могут измениться.",
  "Refresh overview": "Обновить", "First visit in this browser. Come back later to compare the board.": "Первый визит в этом браузере. При следующем визите здесь появятся изменения.",
  "What changed while I was away?": "Что изменилось, пока меня не было?", "Since": "С", "New": "Новые", "Changed": "Изменились",
  "In progress": "В работе", "No longer on board": "Ушли с доски",
  "Items can leave the board for several reasons. Completion is not assumed.": "Задачи могут исчезнуть с доски по разным причинам. Их выполнение не подтверждено.",
  "Why is this card here?": "Почему эта задача здесь?", "What does this mean and what should I check?": "Что это значит и что стоит проверить?",
  "What is happening with": "Что происходит с", "What’s blocked?": "Что застряло?", "What needs me first?": "С чего начать?",
  "· Read only": "· Только чтение", "Clear chat": "Очистить", "Conversation": "Диалог", "Board overview": "Сводка по доске",
  "Connection lost. The last reading may be out of date.": "Нет связи. Данные могут быть устаревшими.",
  "Claude unavailable · Board overview": "Claude недоступен · Сводка по доске", "· Partial view": "· Неполные данные",
  "Checking the board…": "Проверяю доску…", "Couldn’t read the board. Check the connection and try again.": "Не удалось прочитать доску. Проверьте связь и попробуйте ещё раз.",
  "Open card ·": "Открыта задача ·", "Ask Zmina a question": "Задать вопрос Zmina", "Ask what’s going on…": "Что происходит?",
  "Send": "Отправить", "Send shares your question, recent chat and a short board summary with Claude. $0.40 budget per question.": "При отправке Claude получит вопрос, последние реплики и краткую сводку. Бюджет на вопрос до $0,40.",
  "Your session": "Ваш сеанс", "Sessions": "Сеансы", "Open another session": "Открыть новый сеанс",
  "Close (the session keeps running)": "Закрыть (сеанс продолжится)", "End session": "Завершить сеанс", " (its conversation is kept)": " (переписка сохранится)",
  ", on the phone as ": ", на телефоне как ", "Name ": "Упомянуть ", " in the session": " в сеансе",
  "Drop a file to hand it to the session, or a card or a document to name it": "Перетащите файл для отправки или карточку или документ для упоминания",
  "Undo": "Отменить", "Session actions": "Действия с сеансом", "Open this role in the Workspace": "Открыть роль в рабочей зоне",
  "Start": "Запустить", "Stop": "Остановить", "Restart": "Перезапустить", "Stopping": "Остановка", "Restarting": "Перезапуск",
  "Working on it…": "Выполняется…", "Not on this machine yet": "Пока недоступно на этой машине", "+ session": "+ сеанс",
  "starting": "запуск", "connecting": "подключение", "connected": "на связи", "connection lost": "нет связи",
  "not connected: reopen the session": "Нет связи. Откройте сеанс заново", ", again in ": ", повтор через ", " is over 8 MiB": " больше 8 МиБ",
  "handing over ": "передаю ", " in ": " через ", "Question": "Вопрос", "asks you": "ждёт ответа", "asks for permission": "просит разрешения",
  "Answered ·": "Ответ отправлен ·", "Not answered ·": "Ответ не отправлен ·", "Recommended": "Рекомендуется", "Send answers": "Отправить ответы",
  "Choose an answer in each part": "Выберите ответ в каждом разделе", " · choose any": " · несколько вариантов",
  "Words of your own: write them in the talk below.": "Свой ответ можно написать в чате ниже.",
  "A question on its screen that this card cannot read.": "На экране агента есть вопрос. Здесь он недоступен.",
  "Answer it in the talk below or its terminal.": "Ответьте в чате ниже или в терминале агента.", "Reading": "Загрузка",
  "at work": "в работе", "waits on you": "ждёт вас", "idle": "свободен", "off": "выключен", "you": "вы",
  "s": "с", "m": "м", "h": "ч", "d": "д", "review: ": "проверка: ",
};

export const tr = (s: string) => lang === "ru" && Object.hasOwn(messages, s) ? messages[s] : s;
