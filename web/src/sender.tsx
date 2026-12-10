import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import {
  ArrowRight, ArrowUpFromLine, Check, ChevronDown, Clipboard, Eye, EyeOff, FileText, Link2,
  QrCode, Settings2, Trash2, Upload, X,
} from 'lucide-react';
import { api, auth, json, ownerPath, readEvents, upload } from './api';
import type { Activity, ApprovalRequest, Owner, Result, Transfer } from './api';
import { bytes, describeError } from './i18n';
import type { Translate } from './i18n';
import { CopyButton, Countdown, Notice } from './widgets';

const accept = '.pdf,.docx,.xlsx,.pptx,.txt,.csv,.png,.jpg,.jpeg,.webp,.mp4,.mp3,.zip';
interface SenderProps { t: Translate; maxFile: number; onExit: () => void }

export default function Sender({ t, maxFile, onExit }: SenderProps) {
  const [kind, setKind] = useState<'file' | 'text'>('file');
  const [nickname, setNickname] = useState('');
  const [file, setFile] = useState<File>();
  const [text, setText] = useState('');
  const [minutes, setMinutes] = useState(1);
  const [pass, setPass] = useState('');
  const [autoApprove, setAutoApprove] = useState(false);
  const [approvals, setApprovals] = useState<ApprovalRequest[]>([]);
  const [oneUse, setOneUse] = useState(false);
  const [maxClaims, setMaxClaims] = useState(0);
  const [dragging, setDragging] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [state, setState] = useState<Transfer['state']>('created');
  const [status, setStatus] = useState<Transfer>();
  const [activity, setActivity] = useState<Activity[]>([]);
  const [progress, setProgress] = useState({ loaded: 0, rate: 0, total: 0 });
  const [owner, setOwner] = useState<Owner>();
  const [result, setResult] = useState<Result>();
  const controller = useRef<AbortController>(null);
  const pending = useRef<Owner>(undefined);
  const input = useRef<HTMLInputElement>(null);
  const resultHeading = useRef<HTMLHeadingElement>(null);
  const isReady = Boolean(result);
  const encodedSize = new TextEncoder().encode(text).length;

  useEffect(() => () => {
    controller.current?.abort();
    const unfinished = pending.current;
    if (unfinished) void api(ownerPath(unfinished), { method: 'DELETE', headers: auth(unfinished), keepalive: true }).catch(() => {});
  }, []);

  useEffect(() => {
    if (!owner) return;
    const stream = new AbortController();
    void readEvents(owner, stream.signal, (snapshot) => {
      setState(snapshot.transfer.state);
      setStatus(snapshot.transfer);
      setActivity(snapshot.events ?? []);
      setApprovals(snapshot.approvals ?? []);
    });
    return () => stream.abort();
  }, [owner]);

  useEffect(() => { if (isReady) resultHeading.current?.focus(); }, [isReady]);

  function select(next?: File) {
    if (!next) return;
    if (next.size === 0 || next.size > maxFile) { setError(describeError(new Error('size'), t)); return; }
    setError('');
    setFile(next);
    setKind('file');
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (controller.current || busy) return;
    const body = kind === 'file' ? file : new Blob([text], { type: 'text/plain;charset=utf-8' });
    if (!body?.size) { setError(t('Выберите файл или добавьте текст.', 'Choose a file or add text.')); return; }
    if (kind === 'text' && encodedSize > 65536) { setError(describeError(new Error('size'), t)); return; }
    const request = new AbortController();
    controller.current = request;
    setError('');
    setState('created');
    setStatus(undefined);
    setActivity([]);
    setProgress({ loaded: 0, rate: 0, total: body.size });
    setBusy(true);
    let response: Owner | undefined;
    try {
      response = await api<Owner>('/api/transfers', json({
        kind, nickname, name: kind === 'file' ? file?.name : 'text.txt', size: body.size,
        minutes, password: pass, maxClaims: oneUse ? 1 : maxClaims, autoApprove,
      }, request.signal));
      pending.current = response;
      setOwner(response);
      const ready = await upload(response, body, request.signal, (loaded, rate) => setProgress({ loaded, rate, total: body.size }));
      pending.current = undefined;
      setStatus(ready.transfer);
      setResult(ready);
      setPass('');
      setText('');
      setFile(undefined);
    } catch (reason) {
      if (response) {
        const failed = response;
        pending.current = undefined;
        void api(ownerPath(failed), { method: 'DELETE', headers: auth(failed), keepalive: true }).catch(() => {});
      }
      setOwner(undefined);
      setError(request.signal.aborted ? t('Загрузка отменена.', 'Upload cancelled.') : describeError(reason, t));
    } finally {
      controller.current = null;
      setBusy(false);
    }
  }

  if (result && owner) {
    return <SenderResult t={t} result={result} current={status ?? result.transfer} owner={owner}
      activity={activity} approvals={approvals} heading={resultHeading}
      update={(next, action) => {
        setStatus(next.transfer);
        setResult({ transfer: next.transfer, code: action === 'revoke' ? undefined : next.code ?? result.code,
          link: action === 'revoke' ? undefined : next.link ?? result.link });
      }} onExit={onExit}/>;
  }

  if (busy) {
    const done = progress.loaded >= progress.total;
    const label = state === 'scanning' ? t('Подготавливаем файл', 'Preparing the file') :
      done ? t('Подготавливаем передачу', 'Preparing your transfer') : t('Передаём данные', 'Uploading your transfer');
    return <section className="panel progress-panel" aria-live="polite">
      <span className="panel-icon"><Upload size={23}/></span>
      <h2 key={label} className="stage-heading">{label}</h2>
      <p>{kind === 'file' ? file?.name : t('Текст', 'Text')}</p>
      <progress aria-label={done ? label : t('Загрузка', 'Upload progress')} value={done ? undefined : progress.loaded} max={progress.total}/>
      {!done && <div className="progress-caption"><span>{bytes(progress.loaded, t)} / {bytes(progress.total, t)}</span>
        <strong>{Math.floor(progress.loaded / progress.total * 100)}%</strong></div>}
      {progress.rate > 0 && !done && <p className="form-note">{bytes(progress.rate, t)}/{t('с', 's')} · ~{Math.ceil((progress.total - progress.loaded) / progress.rate)} {t('с', 's')}</p>}
      <button className="secondary" onClick={() => controller.current?.abort()}><X size={17}/>{t('Отменить', 'Cancel')}</button>
    </section>;
  }

  return <form className="panel form-panel" onSubmit={submit}
    onPaste={(event) => {
      const pasted = [...event.clipboardData.files].find((item) => item.size > 0);
      if (pasted) { event.preventDefault(); select(pasted); }
    }}>
    <label className="field">{t('Ваш никнейм', 'Your nickname')}
      <input required autoComplete="off" autoCapitalize="none" spellCheck={false} minLength={3} maxLength={32}
        pattern="[A-Za-z0-9_\\-]{3,32}"
        value={nickname} onChange={(e) => setNickname(e.target.value)}/>
      <span className="form-note">{t('Получатель введёт этот никнейм вместе с кодом.', 'The recipient enters this nickname with the code.')}</span>
    </label>
    <div className="choice" role="group" aria-label={t('Тип передачи', 'Transfer type')}>
      <button type="button" aria-pressed={kind === 'file'} onClick={() => setKind('file')}><Upload size={16}/>{t('Файл', 'File')}</button>
      <button type="button" aria-pressed={kind === 'text'} onClick={() => setKind('text')}><FileText size={16}/>{t('Текст', 'Text')}</button>
    </div>
    {kind === 'file' && (file ? <div className="file-selected"><span className="panel-icon"><FileText size={21}/></span>
      <span><strong>{file.name}</strong><small>{bytes(file.size, t)}</small></span>
      <button type="button" className="icon-button" aria-label={t('Убрать файл', 'Remove file')} onClick={() => setFile(undefined)}><X size={18}/></button>
    </div> : <div className={dragging ? 'drop is-dragging' : 'drop'}
      onDragOver={(event) => { event.preventDefault(); setDragging(true); }}
      onDragLeave={() => setDragging(false)}
      onDrop={(event) => { event.preventDefault(); setDragging(false); select(event.dataTransfer.files[0]); }}>
      <input ref={input} hidden type="file" accept={accept} onChange={(event) => {
        select(event.target.files?.[0]); event.target.value = '';
      }}/>
      <ArrowUpFromLine size={25} aria-hidden="true"/>
      <button className="drop-button" type="button" onClick={() => input.current?.click()}>{t('Выбрать файл', 'Choose file')}</button>
      <span>{t('или перетащите его сюда', 'or drop it here')} · {bytes(maxFile, t)}</span>
      <small>PDF, DOCX, PPTX, XLSX, TXT, CSV, PNG, JPG, WEBP, MP4, MP3, ZIP</small>
    </div>)}
    {kind === 'text' && <label className="field">{t('Текст, ссылка или код', 'Text, link, or code')}
      <textarea required value={text} maxLength={65536} onChange={(event) => setText(event.target.value)} rows={6}
        placeholder={t('Вставьте или напишите текст…', 'Paste or enter text…')}/>
      <div className="text-meta"><button type="button" className="inline-button" onClick={async () => {
        try { setText((await navigator.clipboard.readText()).slice(0, 65536)); }
        catch { setError(t('Вставьте текст через Ctrl+V или меню браузера.', 'Paste using Ctrl+V or your browser menu.')); }
      }}><Clipboard size={15}/>{t('Вставить', 'Paste')}</button><span>{bytes(encodedSize, t)} / 64 {t('КиБ', 'KiB')}</span></div>
    </label>}
    <details className="settings"><summary><Settings2 size={17}/>{t('Настройки передачи', 'Transfer settings')}<ChevronDown size={16}/></summary>
      <div className="settings-grid">
        <label className="field">{t('Срок хранения', 'Retention')}
          <select value={minutes} onChange={(event) => setMinutes(Number(event.target.value))}>
            <option value="1">{t('1 минута', '1 minute')}</option>
            <option value="5">{t('5 минут', '5 minutes')}</option>
            <option value="15">{t('15 минут', '15 minutes')}</option>
          </select>
        </label>
        <label className="field">{t('Лимит получений', 'Access limit')}
          <input type="number" min={0} max={100} disabled={oneUse} value={oneUse ? 1 : maxClaims} onChange={(event) => setMaxClaims(Number(event.target.value))}/>
          <span className="form-note">{t('0 — без ограничения', '0 means unlimited')}</span>
        </label>
        <label className="field wide">{t('Пароль', 'Password')}
          <input value={pass} minLength={8} maxLength={128} type="password" autoComplete="new-password"
            onChange={(event) => setPass(event.target.value)} placeholder={t('По желанию, от 8 символов', 'Optional, at least 8 characters')}/>
        </label>
        <label className="check wide"><input type="checkbox" checked={autoApprove} onChange={(event) => setAutoApprove(event.target.checked)}/>{t('Автоподтверждение', 'Auto-approve recipients')}</label>
        <label className="check wide"><input type="checkbox" checked={oneUse} onChange={(event) => setOneUse(event.target.checked)}/>{t('Одноразовое получение', 'One-time access')}</label>
      </div>
    </details>
    <Notice message={error}/>
    <button className="primary full" type="submit">{t('Поделиться', 'Share')}<ArrowRight size={19}/></button>
  </form>;
}

interface ResultProps {
  t: Translate; result: Result; current: Transfer; owner: Owner; activity: Activity[]; approvals: ApprovalRequest[];
  heading: React.RefObject<HTMLHeadingElement | null>; onExit: () => void;
  update: (next: Result, action: string) => void;
}

function SenderResult({ t, result, current, owner, activity, approvals, heading, onExit, update }: ResultProps) {
  const [qr, setQr] = useState<{ url: string; image?: string; failed?: boolean }>();
  const [codeHidden, setCodeHidden] = useState(false);
  const [showQR, setShowQR] = useState(false);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const url = result.link ? `${location.origin}/${result.link}` : '';

  useEffect(() => {
    if (!showQR || !url) return;
    let active = true;
    void import('qrcode').then(({ toDataURL }) => toDataURL(url, { scale: 8, margin: 4, errorCorrectionLevel: 'M' }))
      .then((image) => { if (active) setQr({ url, image }); })
      .catch(() => { if (active) setQr({ url, failed: true }); });
    return () => { active = false; };
  }, [showQR, url]);

  async function manage(action: string, values?: { request?: string; autoApprove?: boolean }) {
    setBusy(true);
    setMessage('');
    try {
      if (action === 'delete') { await api(ownerPath(owner), { method: 'DELETE', headers: auth(owner) }); onExit(); return; }
      const next = await api<Result>(`${ownerPath(owner)}/manage`, { ...json({ action, ...values }), headers: { ...auth(owner), 'Content-Type': 'application/json' } });
      if (action === 'link' || action === 'revoke') { setShowQR(false); setQr(undefined); }
      update(next, action);
    } catch (reason) {
      setMessage(reason instanceof Error ? reason.message : 'network');
    } finally {
      setBusy(false);
    }
  }

  const visibleQR = showQR && qr?.url === url ? qr : undefined;

  return <section className="panel result-panel workflow-result">
    <div className="result-top"><span className="panel-icon"><Check size={23}/></span>
      <div><h2 ref={heading} tabIndex={-1}>{current.state === 'paused' ? t('Передача на паузе', 'Transfer paused') : t('Передача готова', 'Ready to share')}</h2>
        <p>{current.kind === 'file' ? current.name : t('Текст', 'Text')} · {bytes(current.size, t)}</p>
      </div><Countdown until={current.expires} t={t}/>
    </div>
    <div className="code-card">
      <div><span>{t('Никнейм', 'Nickname')}</span><strong>{current.nickname}</strong></div>
      <div className="code-value">
        <span>{t('Код получения', 'Access code')}</span>
        <div className="code-line">
          <strong className="digits"><span key={String(codeHidden)}>{result.code ? codeHidden ? '••• •••' : result.code.replace(/^(...)/, '$1 ') : '—'}</span></strong>
          {result.code && <button type="button" className="icon-button code-eye"
            aria-label={codeHidden ? t('Показать код', 'Show code') : t('Скрыть код', 'Hide code')}
            onClick={() => setCodeHidden(!codeHidden)}>{codeHidden ? <EyeOff size={17}/> : <Eye size={17}/>}</button>}
        </div>
      </div>
      {current.codeExpires && <Countdown until={current.codeExpires} t={t}/>}
    </div>
    {!current.autoApprove && <div className="approval-panel" aria-live="polite">
      {approvals.length > 0 ? <ul>
        {approvals.map(({ id, recipient }) => <li key={id}>
          <span>{recipient || t('Гость', 'Guest')}</span>
          <button type="button" className="primary" disabled={busy} onClick={() => void manage('approve', { request: id })}>
            {t('Разрешить передачу', 'Allow transfer')}
          </button>
        </li>)}
      </ul> : <p className="form-note">{t('Оставьте страницу открытой, чтобы разрешить получение.', 'Keep this page open to approve recipients.')}</p>}
    </div>}
    {url && <p className="share-address"><b>{t('Ссылка', 'Link')}</b> <span>{url}</span></p>}
    <div className="button-group">
      {result.code && <CopyButton t={t} value={`${current.nickname} ${result.code}`} label={t('Никнейм и код', 'Nickname and code')}/>}
      {url && <>
        <CopyButton t={t} value={url} label={t('Скопировать ссылку', 'Copy link')}/>
        <button className="secondary" aria-expanded={showQR} onClick={() => { if (!showQR && qr?.failed) setQr(undefined); setShowQR(!showQR); }}><QrCode size={18}/>{t('QR-код', 'QR code')}</button>
      </>}
    </div>
    {showQR && url && <div className="qr-card">
      {visibleQR?.image ? <>
        <img width="220" height="220" alt={t('QR-код прямой ссылки', 'QR code for direct access')} src={visibleQR.image}/>
        <a className="secondary" href={visibleQR.image} download="kkk-share-qr.png">{t('Сохранить PNG', 'Save PNG')}</a>
      </> : visibleQR?.failed ? <Notice message={t('Не удалось создать QR-код. Закройте его и откройте снова.', 'Could not create the QR code. Close it and open it again.')}/> :
        <div className="qr-loading" role="status">
          <div className="qr-placeholder" aria-hidden="true">{Array.from({ length: 49 }, (_, cell) => <span key={cell}/>)}</div>
          <span>{t('Создаём QR-код…', 'Generating QR code…')}</span>
        </div>}
    </div>}
    <details className="settings">
      <summary><Settings2 size={17}/>{t('Управление передачей', 'Manage transfer')}<ChevronDown size={16}/></summary>
      <label className="check">
        <input type="checkbox" checked={current.autoApprove} disabled={busy}
          onChange={(event) => void manage('approval-mode', { autoApprove: event.target.checked })}/>
        {t('Автоподтверждение', 'Auto-approve recipients')}
      </label>
      <p className="form-note">{t('Получения', 'Claims')}: {current.claims}{current.maxClaims ? ` / ${current.maxClaims}` : ''}</p>
      <div className="button-group">
        <button className="secondary" disabled={busy} onClick={() => void manage('code')}>{t('Обновить код', 'Renew code')}</button>
        <button className="secondary" disabled={busy} onClick={() => void manage('link')}><Link2 size={17}/>{t('Новая ссылка', 'New link')}</button>
        <button className="secondary" disabled={busy} onClick={() => void manage(current.state === 'paused' ? 'resume' : 'pause')}>
          {current.state === 'paused' ? t('Возобновить', 'Resume') : t('Приостановить', 'Pause')}
        </button>
        <button className="secondary" disabled={busy} onClick={() => void manage('revoke')}>{t('Отозвать доступ', 'Revoke access')}</button>
        <button className="secondary danger" disabled={busy} onClick={() => setConfirmDelete(true)}><Trash2 size={16}/>{t('Удалить', 'Delete')}</button>
      </div>
      {confirmDelete && <div className="confirm">
        <p>{t('Удалить передачу и закрыть к ней доступ?', 'Delete the transfer and end access?')}</p>
        <div className="button-group">
          <button className="secondary danger" disabled={busy} onClick={() => void manage('delete')}>{t('Да, удалить', 'Delete transfer')}</button>
          <button className="secondary" onClick={() => setConfirmDelete(false)}>{t('Отмена', 'Cancel')}</button>
        </div>
      </div>}
    </details>
    {current.kind === 'file' && activity.length > 0 && <section>
      <h3 className="recipients-heading">{t('Кто получил файл', 'Who received the file')}</h3>
      <ul className="activity">{activity.map(({ recipient, ip, at }, index) => <li key={`${at}-${index}`}>
        <span>{recipient || t('Гость', 'Guest')}</span>
        {ip && <span>{ip}</span>}
      </li>)}</ul>
    </section>}
    <Notice message={message ? describeError(new Error(message), t) : ''}/>
    <button className="inline-button" onClick={onExit}>{t('Завершить сеанс', 'End session')}<ArrowRight size={16}/></button>
  </section>;
}
