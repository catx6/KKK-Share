import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import {
  ArrowDownToLine, ArrowLeft, ArrowRight, ArrowRightLeft, ArrowUpFromLine, ArrowUpRight,
  CircleHelp, Clock3, Globe2, Moon, ShieldCheck, Sun, X,
} from 'lucide-react';
import '@fontsource-variable/onest';
import './style.css';
import type { Locale, Translate } from './i18n';

const Sender = lazy(() => import('./sender'));
const Receiver = lazy(() => import('./receiver'));
type Info = 'help' | 'privacy' | 'rules';
type Mode = 'home' | 'share' | 'receive';

function initialLink() { return new URLSearchParams(location.hash.slice(1)).get('r') ?? ''; }

function App() {
  const [locale, setLocale] = useState<Locale>('ru');
  const [dark, setDark] = useState(() => matchMedia('(prefers-color-scheme: dark)').matches);
  const [link, setLink] = useState(initialLink);
  const [mode, setMode] = useState<Mode>(() => initialLink() ? 'receive' : 'home');
  const [info, setInfo] = useState<Info>();
  const [maxFile, setMaxFile] = useState(104857600);
  const help = useRef<HTMLDialogElement>(null);
  const mainHeading = useRef<HTMLHeadingElement>(null);
  const moved = useRef(false);
  const t: Translate = (ru, en) => locale === 'ru' ? ru : en;
  useEffect(() => { document.documentElement.lang = locale; }, [locale]);
  useEffect(() => { document.documentElement.dataset.theme = dark ? 'dark' : 'light'; }, [dark]);
  useEffect(() => {
    fetch('/api/config').then((r) => r.json()).then(({ maxFile }) => { if (typeof maxFile === 'number') setMaxFile(maxFile); }).catch(() => {});
  }, []);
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
      if (location.hash) history.replaceState(null, '', location.pathname);
      setLink('');
    }
    setMode(next);
  }

  return <>
    <a className="skip" href="#main">{t('К содержимому', 'Skip to content')}</a>
    <header className="site-header">
      <div className="header-inner">
        <button className="brand" type="button" onClick={() => go('home')} aria-label="KKK Share">
          <span className="brand-mark"><ArrowRightLeft size={18}/></span>
          <span>KKK <b>Share</b></span>
        </button>
        <div className="header-tools">
          <button className="help-button" aria-label={t('Как это работает', 'How it works')} onClick={() => setInfo('help')}><CircleHelp size={17}/><span>{t('Как это работает', 'How it works')}</span></button>
          <span className="header-rule" />
          <button className="language" onClick={() => setLocale(locale === 'ru' ? 'en' : 'ru')} aria-label={t('Switch to English', 'Переключить на русский')}><Globe2 size={17}/>{locale.toUpperCase()}</button>
          <button className="icon-button" onClick={() => setDark(!dark)} aria-label={dark ? t('Светлая тема', 'Light theme') : t('Тёмная тема', 'Dark theme')}>{dark ? <Sun size={18}/> : <Moon size={18}/>}</button>
        </div>
      </div>
    </header>
    <main id="main" className={mode === 'home' ? 'landing' : 'workspace'}>
      <div className="backdrop" aria-hidden="true"/>
      {mode === 'home' ? <div className="home-content">
        <div className="home-intro">
          <div className="service-label"><span/><span>{t('Без регистрации', 'No sign-up')}</span></div>
          <h1 ref={mainHeading} tabIndex={-1}>{t('Файлы и текст', 'Files and text')}<br/><em>{t('между устройствами', 'across devices')}</em></h1>
          <p>{t('Отправьте презентацию, фото или текст. Откройте на другом устройстве по коду, ссылке или QR.', 'Send a presentation, a photo, or a note. Open it on another device with a code, link, or QR.')}</p>
        </div>
        <div className="actions">
          <button className="action-card action-send" onClick={() => go('share')}>
            <span className="action-icon"><ArrowUpFromLine size={23}/></span>
            <span className="action-arrow"><ArrowUpRight size={21}/></span>
            <strong>{t('Поделиться', 'Share')}</strong>
            <small>{t('Загрузите файл или вставьте текст', 'Upload a file or paste text')}</small>
          </button>
          <button className="action-card action-receive" onClick={() => go('receive')}>
            <span className="action-icon"><ArrowDownToLine size={23}/></span>
            <span className="action-arrow"><ArrowUpRight size={21}/></span>
            <strong>{t('Принять', 'Receive')}</strong>
            <small>{t('Введите никнейм и код отправителя', 'Enter the sender’s nickname and code')}</small>
          </button>
        </div>
        <div className="facts">
          <span><ArrowUpFromLine size={16}/>{t(`До ${maxFile / 1048576} МиБ`, `Up to ${maxFile / 1048576} MiB`)}</span>
          <span><ShieldCheck size={17}/>{t('Проверка файлов', 'File scanning')}</span>
          <span><Clock3 size={16}/>{t('Автоудаление', 'Automatic expiry')}</span>
        </div>
      </div> : <div className="workspace-content">
        <button className="back" onClick={() => go('home')}><ArrowLeft size={17}/>{t('На главную', 'Back to home')}</button>
        <h1 ref={mainHeading} tabIndex={-1} className="workspace-heading">{mode === 'share' ? t('Поделиться', 'Share') : t('Принять', 'Receive')}</h1>
        <Suspense fallback={<div className="panel" role="status">{t('Открываем форму…', 'Opening form…')}</div>}>
          {mode === 'share' ? <Sender key="share" t={t} maxFile={maxFile} onExit={() => go('home')}/> :
            <Receiver key={link || 'code'} t={t} initialLink={link} onExit={() => go('home')}/>}
        </Suspense>
      </div>}
    </main>
    <footer className="site-footer"><div className="footer-inner">
      <span className="footer-brand">KKK <b>Share</b></span>
      <nav aria-label={t('Информация о сервисе', 'Service information')}>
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
        <p>{t('Файлы и текст временно хранятся на сервере. Вы задаёте срок от 15 минут до 24 часов. По истечении срока доступ закрывается, а фоновая задача удаляет содержимое и метаданные.', 'Files and text are stored on the server for 15 minutes to 24 hours, as chosen by the sender. Expiry ends access, then a background task deletes the content and metadata.')}</p>
        <p>{t('Сервис хранит краткосрочные cookies получения и использует IP для ограничения запросов. Передача по ссылке или коду открывается тому, кому вы их передали.', 'The service uses short-lived receiving cookies and IP addresses for rate limiting. Anyone you give the link or nickname and code can attempt to open it.')}</p>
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
