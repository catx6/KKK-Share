# HTTP API

Запросы с JSON используют `Content-Type: application/json`. Изменяющие запросы должны передавать `Origin` установленного сайта. Сервер возвращает объект `{"error":"code"}` и HTTP-статус при ошибке.

| Метод и путь | Назначение |
| --- | --- |
| `GET /healthz` | Готовность PostgreSQL, Redis и ClamAV |
| `GET /api/config` | Лимиты файла и текста в байтах и поле `vpnUrl` только при включённой рекламе |
| `POST /api/transfers` | Резервация, ответ `{id, owner}` |
| `PUT /api/transfers/{id}/content` | Бинарный поток, ответ `{transfer, code, link}` |
| `GET /api/transfers/{id}/events` | Поток SSE авторизованного владельца с актуальными данными и историей |
| `POST /api/transfers/{id}/manage` | Действие владельца |
| `DELETE /api/transfers/{id}` | Удаление передачи владельцем |
| `POST /api/receive` | Открытие сессии, данные передачи и HttpOnly cookie |
| `POST /api/receive/{id}/text` | Содержимое текстовой передачи |
| `GET /api/receive/{id}/status` | Состояние ожидающей сессии по cookie |
| `GET /api/download/{id}` | Скачивание с действующей cookie получателя |
| `POST /api/receive/{id}/report` | Жалоба, причина `other`, `malware` или `illegal` |
| `DELETE /api/receive/{id}` | Закрытие сессии получателя |

Создание принимает `nickname`, `kind` (`file` или `text`), `name`, `size`, необязательные `minutes`, `maxClaims`, `password` и `autoApprove`. По умолчанию `autoApprove` равно `true`. Гостевой `minutes` принимает 1, 5 или 15, по умолчанию 1. Отсчёт начинается после подготовки передачи. Для загрузки нужен `application/octet-stream` и `Authorization: Bearer <owner>`. Тот же заголовок нужен для SSE и действий владельца.

Действия принимают `{"action":"code"}`. Другие значения — `link` (выпустить новую ссылку и закрыть старые сессии), `revoke`, `pause`, `resume`. Получение принимает `{nickname, code}` или `{link}`, с необязательным `password`. Значение `link` — восемь символов из пути `/<link>`. Ранее выданные 43-символьные ссылки с фрагментом поддерживаются до истечения их срока. Для входа по коду доступен необязательный `recipient`. Проверки короткого пути и API используют общий лимит в 10 промахов за 15 минут на IP.

Коды ошибок включают `not_found`, `password_required`, `password_wrong`, `used`, `size`, `format`, `blocked`, `scanner`, `rate`, `busy` и `services`.

Пока сессия ждёт разрешения, ответ получения и проверка статуса содержат только `id`, `expires` и `pending: true`. Запросы к содержимому возвращают 403. Владелец получает список `approvals` в SSE и разрешает конкретный запрос действием `approve` с полем `request`. Действие `approval-mode` принимает `autoApprove: true|false`. Включение подтверждает активные запросы и разрешает новые автоматически. Выключение требует подтверждения для новых сессий.
