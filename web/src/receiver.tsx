import { useEffect, useEffectEvent, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { ArrowDownToLine, ArrowRight, FileText, Flag, Hourglass, KeyRound, ShieldCheck } from 'lucide-react';
import { api, json } from './api';
import type { PendingTransfer, Reception, Transfer } from './api';
import { bytes, describeError } from './i18n';
import type { Translate } from './i18n';
import { CopyButton, Countdown, Notice, saveText } from './widgets';

interface ReceiverProps { t: Translate; initialLink: string; onExit: () => void }

export default function Receiver({ t, initialLink, onExit }: ReceiverProps) {
  const [link, setLink] = useState(initialLink);
  const [nickname, setNickname] = useState('');
  const [recipient, setRecipient] = useState('');
  const [code, setCode] = useState('');
  const [password, setPassword] = useState('');
  const [needsPassword, setNeedsPassword] = useState(false);
  const [pending, setPending] = useState<PendingTransfer>();
  const [waitError, setWaitError] = useState('');
  const [transfer, setTransfer] = useState<Transfer>();
  const [text, setText] = useState<string>();
  const [highlight, setHighlight] = useState(false);
  const [message, setMessage] = useState('');
  const [codeFeedback, setCodeFeedback] = useState<'idle' | 'valid' | 'invalid'>('idle');
  const [busy, setBusy] = useState(Boolean(initialLink));
  const [reported, setReported] = useState(false);
  const [reason, setReason] = useState('other');
  const codeField = useRef<HTMLInputElement>(null);
  const nicknameField = useRef<HTMLInputElement>(null);
  const passwordField = useRef<HTMLInputElement>(null);
  const resultHeading = useRef<HTMLHeadingElement>(null);
  const sessionId = useRef('');
  const opening = useRef<AbortController>(null);
  const firstAccess = useRef(false);
  const rejectedCode = useRef('');
  const codeKey = nickname.toLowerCase() + code;

  useEffect(() => {
    if (initialLink && !firstAccess.current) {
      firstAccess.current = true;
      history.replaceState(null, '', '/');
      void receive({ link: initialLink });
    } else if (!initialLink) codeField.current?.focus();
    return () => {
      opening.current?.abort();
      if (sessionId.current) void api(`/api/receive/${sessionId.current}`, { method: 'DELETE', keepalive: true }).catch(() => {});
    };
  // Consume the incoming sharing address only on mount.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialLink]);

  useEffect(() => { if (needsPassword) passwordField.current?.focus(); }, [needsPassword]);
  useEffect(() => { if (transfer || pending) resultHeading.current?.focus(); }, [transfer, pending]);

  function rejectCode(error: string) {
    setCode('');
    setCodeFeedback('invalid');
    setMessage(error);
    codeField.current?.focus();
  }

  useEffect(() => {
    if (!pending) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function check() {
      if (!pending) return;
      try {
        const status = await api<Reception>(`/api/receive/${pending.id}/status`, { signal: controller.signal });
        if (controller.signal.aborted) return;
        if (!status.pending) {
          setPending(undefined);
          setTransfer(status);
          return;
        }
      } catch (reason) {
        if (controller.signal.aborted) return;
        const error = reason instanceof Error ? reason.message : 'network';
        if (error === 'not_found' || Date.now() >= Date.parse(pending.expires)) {
          setWaitError('not_found');
          return;
        }
      }
      timer = setTimeout(() => void check(), 2500);
    }
    timer = setTimeout(() => void check(), 850);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [pending]);

  async function acknowledgeCode(signal: AbortSignal) {
    setCodeFeedback('valid');
    if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
      await new Promise<void>((resolve) => setTimeout(resolve, 150));
    }
    return !signal.aborted;
  }

  async function receive(data: object, checkCode?: 'auto' | 'submit') {
    if (opening.current) return;
    const controller = new AbortController();
    opening.current = controller;
    setBusy(true);
    setMessage('');
    try {
      const result = await api<Reception>('/api/receive', json(data, controller.signal));
      sessionId.current = result.id;
      if (checkCode && !await acknowledgeCode(controller.signal)) return;
      if (result.pending) { setWaitError(''); setPending(result); }
      else setTransfer(result);
      setLink('');
      setCode('');
      setPassword('');
    } catch (reason) {
      if (controller.signal.aborted) return;
      const name = reason instanceof Error ? reason.message : 'network';
      if (name === 'not_found' && checkCode) {
        rejectedCode.current = codeKey;
        if (checkCode === 'submit') rejectCode(name);
        return;
      }
      if (name === 'password_required' && checkCode && !await acknowledgeCode(controller.signal)) return;
      if (name === 'password_required' || name === 'password_wrong') {
        setCodeFeedback('idle');
        setNeedsPassword(true);
      }
      else if (name === 'not_found') { setLink(''); setNeedsPassword(false); }
      setMessage(name);
    } finally {
      opening.current = null;
      setBusy(false);
    }
  }

  const verifyAutomatically = useEffectEvent(() => {
    if (link || needsPassword || transfer || pending || opening.current || code.length !== 6) return;
    if (!/^[A-Za-z0-9_-]{3,32}$/.test(nickname) || (recipient && !/^[A-Za-z0-9_-]{3,32}$/.test(recipient))) return;
    if (rejectedCode.current !== codeKey) void receive({ nickname, code, recipient }, 'auto');
  });

  useEffect(() => { verifyAutomatically(); }, [link, needsPassword, transfer, pending, nickname, code, recipient]);

  function updateCode(value: string) {
    const next = value.replace(/\D/g, '').slice(0, 6);
    if (next === code) return;
    rejectedCode.current = '';
    setCodeFeedback('idle');
    setMessage('');
    setCode(next);
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!link && code.length !== 6) { codeField.current?.focus(); setMessage('invalid'); return; }
    if (!link && !needsPassword && rejectedCode.current === codeKey) {
      rejectCode('not_found');
      return;
    }
    void receive(link ? { link, password } : { nickname, code, password, recipient }, link || needsPassword ? undefined : 'submit');
  }

  function edit() {
    setLink(''); setCode(''); setPassword(''); setNeedsPassword(false); setMessage(''); setCodeFeedback('idle');
    requestAnimationFrame(() => nicknameField.current?.focus());
  }

  async function openText() {
    if (!transfer || busy) return;
    setBusy(true); setMessage('');
    try {
      const result = await api<{ text: string }>(`/api/receive/${transfer.id}/text`, json({}));
      setText(result.text);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'network');
    } finally { setBusy(false); }
  }

  async function end() {
    setBusy(true);
    try {
      if (sessionId.current) await api(`/api/receive/${sessionId.current}`, { method: 'DELETE' });
      sessionId.current = '';
      onExit();
    } catch {
      setTransfer(undefined);
      setText(undefined);
      if (pending) setWaitError('session');
      else setMessage('session');
    } finally { setBusy(false); }
  }

  async function report(event: FormEvent) {
    event.preventDefault();
    if (!transfer) return;
    setBusy(true); setMessage('');
    try {
      await api(`/api/receive/${transfer.id}/report`, json({ reason }));
      setReported(true);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'network');
    } finally { setBusy(false); }
  }

  if (pending) return <section className="panel result-panel">
    <div className="result-top">
      <span className="panel-icon"><Hourglass size={22}/></span>
      <div>
        <h2 tabIndex={-1} ref={resultHeading}>{waitError ? t('Ожидание завершено', 'Waiting ended') : t('Ждём разрешения', 'Awaiting approval')}</h2>
        {!waitError && <p>{t('Отправитель должен разрешить передачу.', 'The sender needs to allow the transfer.')}</p>}
      </div>
      <Countdown until={pending.expires} t={t}/>
    </div>
    <Notice message={waitError ? describeError(new Error(waitError), t) : ''}/>
    <button className="inline-button" disabled={busy} onClick={() => void end()}>{t('Завершить сеанс', 'End session')}<ArrowRight size={16}/></button>
  </section>;

  if (transfer) return <section className="panel result-panel receive-result">
    <div className="result-top"><span className="panel-icon"><FileText size={23}/></span>
      <div><h2 ref={resultHeading} tabIndex={-1}>{transfer.kind === 'file' ? transfer.name : t('Текст', 'Text')}</h2>
      <p>{transfer.nickname} · {bytes(transfer.size, t)}{transfer.kind === 'file' && ` · ${transfer.name.split('.').at(-1)?.toUpperCase()}`}</p></div>
      <Countdown until={transfer.expires} t={t}/>
    </div>
    {transfer.kind === 'file' && <>
      <a className="primary full" href={`/api/download/${transfer.id}`} download>{t('Скачать файл', 'Download file')}<ArrowDownToLine size={19}/></a>
    </>}
    {transfer.kind === 'text' && (text === undefined ?
      <button className="primary full" disabled={busy} onClick={() => void openText()}>{t('Открыть текст', 'Open text')}<ArrowRight size={19}/></button> :
      <><pre className="text-preview" tabIndex={0} aria-label={t('Полученный текст', 'Received text')}>{highlight ? <Highlighted text={text}/> : text}</pre>
        <div className="button-group"><CopyButton value={text} label={t('Скопировать текст', 'Copy text')} t={t}/>
          <button className="secondary" onClick={() => saveText(text)}><ArrowDownToLine size={17}/>{t('Скачать TXT', 'Download TXT')}</button>
          <button className="secondary" aria-pressed={highlight} onClick={() => setHighlight(!highlight)}>{t('Подсветка кода', 'Highlight code')}</button>
        </div></>)}
    <details className="settings"><summary><Flag size={16}/>{t('Пожаловаться', 'Report transfer')}</summary>
      {reported ? <p role="status">{t('Жалоба отправлена.', 'Report submitted.')}</p> :
        <form className="report-form" onSubmit={(event) => void report(event)}>
          <label className="field">{t('Причина', 'Reason')}
            <select value={reason} onChange={(event) => setReason(event.target.value)}>
              <option value="other">{t('Другая причина', 'Other reason')}</option>
              <option value="malware">{t('Вредоносное содержимое', 'Malicious content')}</option>
              <option value="illegal">{t('Незаконное содержимое', 'Illegal content')}</option>
            </select></label>
          <button className="secondary" disabled={busy}>{t('Отправить жалобу', 'Submit report')}</button>
        </form>}
    </details>
    <Notice message={message ? describeError(new Error(message), t) : ''}/>
    <button className="inline-button" disabled={busy} onClick={() => void end()}>{t('Завершить сеанс', 'End session')}<ArrowRight size={16}/></button>
  </section>;

  if (link && !needsPassword && !message) return <section className="panel progress-panel" role="status">
    <span className="panel-icon"><ShieldCheck size={22}/></span><h2>{t('Проверяем ссылку', 'Checking the link')}</h2>
  </section>;

  return <form className="panel form-panel receive-panel" data-code-feedback={codeFeedback} onSubmit={submit}>
    {needsPassword ? <>
      <span className="panel-icon"><KeyRound size={23}/></span>
      <h2 className="stage-heading">{t('Введите пароль', 'Enter the password')}</h2>
      <label className="field">{t('Пароль отправителя', 'Password from sender')}
        <input ref={passwordField} required type="password" maxLength={128} autoComplete="off" value={password}
          onChange={(event) => setPassword(event.target.value)}/>
      </label>
    </> : !link ? <>
      <label className="field code-nickname">{t('Никнейм отправителя', 'Sender’s nickname')}
        <input ref={nicknameField} readOnly={busy} required minLength={3} maxLength={32} autoComplete="off" autoCapitalize="none" spellCheck={false}
          pattern="[A-Za-z0-9_\\-]{3,32}" value={nickname} onChange={(event) => { setCodeFeedback('idle'); setMessage(''); setNickname(event.target.value); }}/>
      </label>
      <label className="field">{t('Шестизначный код', 'Six-digit code')}
        <span className="code-input">
          <input ref={codeField} inputMode="numeric" autoComplete="one-time-code" value={code} readOnly={busy}
            aria-invalid={codeFeedback === 'invalid' || undefined}
            onChange={(event) => updateCode(event.target.value)}
            onPaste={(event) => { event.preventDefault(); if (!busy) updateCode(event.clipboardData.getData('text')); }}/>
          <span className="code-slots" aria-hidden="true">{Array.from({ length: 6 }, (_, index) =>
            <span className={index === Math.min(code.length, 5) ? 'slot active' : 'slot'} key={index}>{code[index] || '·'}</span>)}</span>
        </span>
        <span className="form-note">{t('Код можно вставить целиком.', 'You can paste the entire code.')}</span>
      </label>
      <label className="field">{t('Ваш никнейм (по желанию)', 'Your nickname (optional)')}
        <input readOnly={busy} minLength={3} maxLength={32} autoComplete="off" autoCapitalize="none" spellCheck={false}
          pattern="[A-Za-z0-9_\-]{3,32}" value={recipient} onChange={(event) => setRecipient(event.target.value)}/>
      </label>
    </> : null}
    {codeFeedback === 'valid' && <p className="form-note code-accepted" role="status">{t('Код принят', 'Code accepted')}</p>}
    <Notice message={message && !(needsPassword && message === 'password_required') ? describeError(new Error(message), t) : ''}/>
    <button className="primary full" disabled={busy}>{codeFeedback === 'valid' ? t('Открываем…', 'Opening…') : busy ? t('Проверяем…', 'Checking…') : t('Принять', 'Receive')}<ArrowRight size={19}/></button>
    {(needsPassword || link) && <button type="button" className="inline-button" onClick={edit}>{t('Ввести другой код', 'Enter a different code')}</button>}
    {sessionId.current && <button type="button" className="inline-button" onClick={() => void end()}>{t('Повторить завершение сеанса', 'Retry closing session')}</button>}
  </form>;
}

function Highlighted({ text }: { text: string }) {
  const pattern = /(?:"[^"\r\n]*"|'[^'\r\n]*'|\b(?:async|await|class|const|def|else|fn|for|func|function|if|import|let|package|return|var|while)\b|\b\d+(?:\.\d+)?\b)/g;
  const parts: React.ReactNode[] = [];
  let previous = 0;
  for (const match of text.matchAll(pattern)) {
    if (parts.length >= 1000) break;
    parts.push(text.slice(previous, match.index), <span className="code-token" key={match.index}>{match[0]}</span>);
    previous = match.index + match[0].length;
  }
  parts.push(text.slice(previous));
  return parts;
}
