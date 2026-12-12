export type Locale = 'ru' | 'en';
export type Translate = (ru: string, en: string) => string;

const errors: Record<string, [string, string]> = {
  nickname: ['Используйте 3–32 латинских символа, цифры, дефис или подчёркивание.', 'Use 3–32 Latin letters, digits, hyphens or underscores.'],
  telegram_username: ['Укажите имя пользователя, которое видно в профиле Telegram.', 'Enter the username shown in your Telegram profile.'],
  verification_expired: ['Срок QR-кода или число попыток исчерпаны. Создайте новый код.', 'The QR code expired or ran out of attempts. Create a new code.'],
  invalid: ['Проверьте введённые данные и попробуйте ещё раз.', 'Check your input and try again.'],
  size: ['Файл пустой, превышает лимит или загрузился не полностью.', 'The file is empty, exceeds the limit, or the upload was incomplete.'],
  format: ['Формат файла не поддерживается, повреждён или не совпадает с расширением.', 'This file format is unsupported, damaged, or does not match the extension.'],
  blocked: ['Антивирус обнаружил угрозу. Передача заблокирована.', 'The antivirus detected a threat. This transfer was blocked.'],
  scanner: ['Проверка файла сейчас недоступна. Попробуйте чуть позже.', 'File scanning is temporarily unavailable. Try again shortly.'],
  storage: ['Хранилище временно заполнено. Попробуйте позже.', 'Storage is temporarily full. Try again later.'],
  not_found: ['Передача не найдена. Проверьте код, ссылку или срок действия.', 'Transfer unavailable. Check the code, link, or expiration time.'],
  approval_required: ['Сначала отправитель должен разрешить передачу.', 'The sender must allow the transfer first.'],
  used: ['Достигнут лимит получений этой передачи.', 'This transfer has reached its access limit.'],
  password_required: ['Эта передача защищена паролем.', 'This transfer is password-protected.'],
  password_wrong: ['Пароль не подошёл. Попробуйте ещё раз.', 'That password did not match. Try again.'],
  busy: ['Сервис занят. Повторите попытку через минуту.', 'The service is busy. Try again in a minute.'],
  rate: ['Слишком много попыток. Немного подождите и повторите.', 'Too many attempts. Wait a little and try again.'],
  services: ['Сервис временно недоступен. Попробуйте ещё раз.', 'The service is temporarily unavailable. Try again.'],
  network: ['Соединение прервалось. Проверьте сеть и повторите попытку.', 'The connection was interrupted. Check your network and try again.'],
  session: ['Не удалось закрыть сессию на сервере. Повторите попытку.', 'The server session could not be closed. Try again.'],
};

export function describeError(error: unknown, t: Translate) {
  const name = error instanceof Error ? error.message : 'network';
  return t(...(errors[name] ?? errors.network));
}

export function bytes(size: number, t: Translate) {
  if (size >= 1048576) return `${(size / 1048576).toFixed(size % 1048576 ? 1 : 0)} ${t('МиБ', 'MiB')}`;
  if (size >= 1024) return `${(size / 1024).toFixed(size % 1024 ? 1 : 0)} ${t('КиБ', 'KiB')}`;
  return `${size} ${t('Б', 'B')}`;
}
