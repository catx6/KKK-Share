import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import {
  ArrowDownToLine, ArrowLeft, ArrowRight, ArrowRightLeft, ArrowUpFromLine,
  ArrowUpRight, Gift, CircleHelp, Globe2, Moon, Sun, UserRound, X,
} from 'lucide-react';
import '@fontsource-variable/onest';
import './style.css';
import { Snow } from './snow';
import type { Locale, Translate } from './i18n';

const Sender = lazy(() => import('./sender'));
const Receiver = lazy(() => import('./receiver'));
const Account = lazy(() => import('./account'));
type Info = 'help' | 'privacy' | 'rules';
type Mode = 'home' | 'share' | 'receive' | 'about' | 'account';

function initialLink() {
  const alias = location.pathname.slice(1);
  if (/^[A-Za-z0-9_-]{8}$/.test(alias)) return alias;
  return new URLSearchParams(location.hash.slice(1)).get('r') ?? '';
}

function App() {
  const [locale, setLocale] = useState<Locale>('ru');
  const [dark, setDark] = useState(() => {
    try { return localStorage.getItem('share-theme') !== 'light'; }
    catch { return true; }
  });
  const [link, setLink] = useState(initialLink);
  const [mode, setMode] = useState<Mode>(() => initialLink() ? 'receive' : location.pathname === '/about' ? 'about' : location.pathname === '/account' ? 'account' : 'home');
  const [info, setInfo] = useState<Info>();
  const [vpnUrl, setVpnUrl] = useState<string>();
  const [maxFile, setMaxFile] = useState(104857600);
  const help = useRef<HTMLDialogElement>(null);
  const mainHeading = useRef<HTMLHeadingElement>(null);
  const moved = useRef(false);
  const t: Translate = (ru, en) => locale === 'ru' ? ru : en;
  useEffect(() => { document.documentElement.lang = locale; }, [locale]);
  useEffect(() => {
    const theme = dark ? 'dark' : 'light';
    document.documentElement.dataset.theme = theme;
    try { localStorage.setItem('share-theme', theme); } catch { /* Storage is optional. */ }
  }, [dark]);
  useEffect(() => {
    if (mode !== 'home') setVpnUrl(undefined);
    if (mode !== 'home' && mode !== 'share') return;
    const controller = new AbortController();
    fetch('/api/config', { signal: controller.signal }).then((r) => r.json()).then(({ maxFile, vpnUrl }) => {
      if (typeof maxFile === 'number') setMaxFile(maxFile);
      setVpnUrl(mode === 'home' && typeof vpnUrl === 'string' && vpnUrl.startsWith('https://t.me/') ? vpnUrl : undefined);
    }).catch(() => {});
    return () => controller.abort();
  }, [mode]);
  useEffect(() => {
    if (moved.current) mainHeading.current?.focus();
  }, [mode]);
  useEffect(() => {
    if (info && !help.current?.open) help.current?.showModal();
  }, [info]);
  useEffect(() => {
    const update = () => {
      const next = initialLink();
      if (next) { setLink(next); setMode('receive'); }
    };
    addEventListener('hashchange', update);
    return () => removeEventListener('hashchange', update);
  }, []);

  function go(next: Mode) {
    moved.current = true;
    if (next === 'home') {
      if (location.pathname !== '/' || location.hash) history.replaceState(null, '', '/');
      setLink('');
    }
    setMode(next);
  }

  return <>
    <a className="skip" href="#main">{t('К содержимому', 'Skip to content')}</a>
    <header className="site-header">
      <div className="header-inner">
        <button className="brand" type="button" onClick={() => go('home')} aria-label="KKK Share">
          <span className="brand-mark"><ArrowRightLeft size={28} strokeWidth={2.9}/></span>
          <span>KKK <b>Share</b></span>
        </button>
        <div className="header-tools">
          <button className="help-button" aria-label={t('Как это работает', 'How it works')} onClick={() => setInfo('help')}><CircleHelp size={17}/><span>{t('Как это работает', 'How it works')}</span></button>
          <span className="header-rule" />
          <a className="icon-button account-link" href="/account" aria-label={t('Аккаунт', 'Account')}><UserRound size={17}/><span>{t('Аккаунт', 'Account')}</span></a>
          <button className="language" onClick={() => setLocale(locale === 'ru' ? 'en' : 'ru')} aria-label={t('Switch to English', 'Переключить на русский')}><Globe2 size={17}/>{locale.toUpperCase()}</button>
          <button className="icon-button" onClick={() => setDark(!dark)} aria-label={dark ? t('Светлая тема', 'Light theme') : t('Тёмная тема', 'Dark theme')}>{dark ? <Sun size={18}/> : <Moon size={18}/>}</button>
        </div>
      </div>
    </header>
    <main id="main" className={mode === 'home' ? 'landing' : 'workspace'}>
      <Snow dark={dark}/>
      {mode === 'home' ? <>
        <div className="hero">
          <div className="ribbon" aria-hidden="true"/>
          <div className="hero-copy">
            <h1 ref={mainHeading} tabIndex={-1}>{t('Файлы и текст.', 'Files and text.')}<br/><em>{t('С экрана на экран.', 'Screen to screen.')}</em></h1>
            <p>{t('Передавайте по ссылке, коду или QR.', 'Send with a link, a code, or a QR code.')}<br/>{t('Работает без регистрации.', 'No sign-up needed.')}</p>
            {vpnUrl && <a className="vpn-offer" href={vpnUrl} target="_blank" rel="noopener noreferrer sponsored">
              <Gift size={16} aria-hidden="true"/>{t('5 дней бесплатного VPN', '5 days of free VPN')}<ArrowUpRight size={15} aria-hidden="true"/>
            </a>}
            <div className="actions">
              <button className="hero-button action-send" onClick={() => go('share')}>{t('Поделиться', 'Share')}<ArrowUpFromLine size={17} aria-hidden="true"/></button>
              <button className="hero-button action-receive" onClick={() => go('receive')}>{t('Принять', 'Receive')}<ArrowDownToLine size={17} aria-hidden="true"/></button>
            </div>
          </div>
        </div>
        <dl className="transfer-facts">
          <div><dt>{t('Размер файла', 'File size')}</dt><dd>{t(`До ${maxFile / 1048576} МиБ`, `Up to ${maxFile / 1048576} MiB`)}</dd></div>
          <div><dt>{t('Срок хранения', 'Retention')}</dt><dd>{t('1–15 мин', '1–15 min')}</dd></div>
          <div><dt>{t('Получение', 'Receive with')}</dt><dd>{t('Код, ссылка, QR', 'Code, link, QR')}</dd></div>
        </dl>
      </> : mode === 'about' ? <div className="workspace-content about-content">
        <a className="back" href="/"><ArrowLeft size={17}/>{t('На главную', 'Back to home')}</a>
        <h1 className="workspace-heading">{t('О проекте', 'About KKK Share')}</h1>
        <p>{t('KKK Share помогает передавать файлы и текст между устройствами. Отправьте работу с телефона на компьютер или поделитесь материалом с одногруппниками.', 'KKK Share moves files and text between devices. Send an assignment from your phone to a computer or share material with classmates.')}</p>
        <p>{t('Для передачи достаточно никнейма. Получатель открывает ссылку, сканирует QR или вводит никнейм и код. При необходимости отправитель может добавить пароль или отозвать доступ.', 'You only need a nickname to send. The recipient opens a link, scans a QR code, or enters a nickname and code. Senders can add a password or revoke access.')}</p>
        <button className="inline-button" onClick={() => setInfo('privacy')}>{t('Как хранятся данные', 'How data is stored')}<ArrowRight size={17}/></button>
      </div> : <div className="workspace-content" key={mode}>
        <button className="back" onClick={() => go('home')}><ArrowLeft size={17}/>{t('На главную', 'Back to home')}</button>
        <h1 ref={mainHeading} tabIndex={-1} className="workspace-heading">{mode === 'account' ? t('Аккаунт', 'Account') : mode === 'share' ? t('Поделиться', 'Share') : t('Принять', 'Receive')}</h1>
        <Suspense fallback={<div className="panel" role="status">{t('Открываем форму…', 'Opening form…')}</div>}>
          {mode === 'account' ? <Account t={t}/> : mode === 'share' ? <Sender key="share" t={t} maxFile={maxFile} onExit={() => go('home')}/> :
            <Receiver key={link || 'code'} t={t} initialLink={link} onExit={() => go('home')}/>}
        </Suspense>
      </div>}
    </main>
    <footer className="site-footer"><div className="footer-inner">
      <span className="footer-brand">KKK <b>Share</b></span>
      <nav aria-label={t('Информация о сервисе', 'Service information')}>
        <a href="/about">{t('О проекте', 'About')}</a>
        <button onClick={() => setInfo('privacy')}>{t('Конфиденциальность', 'Privacy')}</button>
        <button onClick={() => setInfo('rules')}>{t('Правила сервиса', 'Terms of use')}</button>
      </nav>
    </div></footer>
    <dialog ref={help} className="help-dialog" aria-labelledby="info-heading" onClose={() => setInfo(undefined)}>
      <button className="icon-button close-info" aria-label={t('Закрыть', 'Close')} onClick={() => help.current?.close()}><X size={20}/></button>
      {info === 'help' && <>
        <h2 id="info-heading">{t('Как это работает', 'How it works')}</h2>
        <ol>
          <li>{t('Откройте «Поделиться». Введите никнейм и выберите файл или текст.', 'Open Share. Enter a nickname and choose a file or text.')}</li>
          <li>{t('Передайте получателю никнейм и шестизначный код, ссылку или QR.', 'Give the recipient your nickname and six-digit code, the link, or the QR.')}</li>
          <li>{t('На другом устройстве откройте «Принять» или перейдите по ссылке.', 'On the other device, open Receive or follow the link.')}</li>
        </ol>
        <button className="primary" onClick={() => { help.current?.close(); go('share'); }}>{t('Поделиться', 'Share')}<ArrowRight size={18}/></button>
      </>}
      {info === 'privacy' && <>
        <h2 id="info-heading">{t('Конфиденциальность', 'Privacy')}</h2>
        <p>{t('Файлы и текст временно хранятся на сервере. Вы задаёте срок от одной до 15 минут. По истечении срока доступ закрывается, а фоновая задача удаляет содержимое и метаданные.', 'Files and text are stored on the server for one to 15 minutes, as chosen by the sender. Expiry ends access, then a background task deletes the content and metadata.')}</p>
        <p>{t('Сервис хранит краткосрочные cookies. IP используется для ограничения запросов, а отправителю после скачивания видна только подсеть. Передача по ссылке или коду открывается тому, кому вы их передали.', 'The service uses short-lived cookies and IP addresses for rate limiting. After a download, the sender can see only the network prefix. Anyone you give the link or nickname and code can attempt to open it.')}</p>
        <p>{t('Для статистики посещений хранится защищённый отпечаток IP до 365 дней. При регистрации сохраняются идентификатор и имя пользователя Telegram.', 'Site analytics retain a keyed IP digest for up to 365 days. Registration stores your Telegram ID and username.')}</p>
      </>}
      {info === 'rules' && <>
        <h2 id="info-heading">{t('Правила сервиса', 'Terms of use')}</h2>
        <p>{t('Передавайте материалы, которыми имеете право делиться. Запрещены вредоносные, незаконные и нарушающие чужие права материалы.', 'Only share material you have the right to distribute. Malware, illegal material, and material infringing others’ rights are prohibited.')}</p>
        <p>{t('Пожаловаться можно из карточки полученной передачи. Оператор может прекратить доступ по жалобе.', 'Use the report action on a received transfer to notify the operator. The operator can disable access to reported content.')}</p>
      </>}
    </dialog>
  </>;
}

createRoot(document.getElementById('root')!).render(<App/>);
