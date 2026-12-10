let runtime = {};
try {
  runtime = await import('/wails/runtime.js');
} catch (error) {
  console.warn('Wails runtime is not available in this browser preview.', error);
}

const Call = runtime.Call || globalThis.wails?.Call || globalThis.window?.wails?.Call;
const Events = runtime.Events || globalThis.wails?.Events || globalThis.window?.wails?.Events;

const SERVICE = 'norvale-launcher/internal/launcher.Service';

const el = (id) => document.getElementById(id);
const clamp = (value, min, max) => Math.max(min, Math.min(max, Number(value) || min));

let instances = [];
let accounts = [];
let versions = [];
let selectedID = '';
let progress = { phase: 'idle', message: 'Ready', current: 0, total: 0, percent: 0 };
let running = false;
let logs = [];

async function invoke(method, ...args) {
  if (!Call?.ByName) throw new Error('Wails runtime unavailable');
  return Call.ByName(`${SERVICE}.${method}`, ...args);
}

function listen(name, handler) {
  if (!Events?.On) return;
  Events.On(name, handler);
}

function eventData(event) {
  return event?.data ?? event?.Data ?? event ?? {};
}

function setError(message = '', target = 'errorMessage') {
  const node = el(target);
  if (!node) return;
  node.textContent = message;
  node.hidden = !message;
}

function render() {
  renderInstances();
  renderLaunch();
  renderAccounts();
  renderProgress();
}

function renderInstances() {
  const list = el('instanceList');
  list.replaceChildren();
  if (instances.length === 0) {
    const empty = document.createElement('p');
    empty.textContent = 'No instances yet. Create one above.';
    list.append(empty);
    return;
  }

  for (const instance of instances) {
    const item = document.createElement('button');
    item.type = 'button';
    item.className = `instance-item${instance.id === selectedID ? ' selected' : ''}`;
    item.dataset.id = instance.id;

    const icon = document.createElement('span');
    icon.className = 'instance-icon';
    icon.setAttribute('aria-hidden', 'true');
    const block = document.createElement('img');
    block.src = './assets/minecraft-crafting-table-front.png';
    block.alt = '';
    icon.append(block);

    const copy = document.createElement('span');
    copy.className = 'instance-copy';
    const title = document.createElement('strong');
    title.textContent = instance.name || 'Instance';
    const detail = document.createElement('small');
    const profile = instance.accountType === 'elyby' ? 'Ely.by' : 'Offline';
    detail.textContent = `${instance.version} · ${instance.ram || 2048} MB · ${profile}`;
    copy.append(title, detail);

    const check = document.createElement('span');
    check.className = 'instance-check';
    check.setAttribute('aria-hidden', 'true');
    const checkIcon = document.createElement('img');
    checkIcon.src = instance.id === selectedID ? './assets/minecraft-checkbox-selected.png' : './assets/minecraft-checkbox.png';
    checkIcon.alt = '';
    check.append(checkIcon);

    item.append(icon, copy, check);
    item.addEventListener('click', async () => {
      selectedID = instance.id;
      render();
      try { await invoke('SelectInstance', instance.id); } catch (error) { setError(error.message); }
    });
    list.append(item);
  }
}

function renderLaunch() {
  const instance = instances.find((item) => item.id === selectedID);
  const heading = el('launchHeading');
  const copy = el('launchCopy');
  const versionSelect = el('launchVersionSelect');
  const playButton = el('playButton');
  const stopButton = el('stopButton');

  if (instance) {
    heading.textContent = instance.name;
    copy.textContent = `${instance.version} · ${instance.ram || 2048} MB · ${instance.accountType === 'elyby' ? 'Ely.by' : 'Offline'}`;
    playButton.disabled = running;
  } else {
    heading.textContent = 'Choose an instance';
    copy.textContent = 'Create or select a world to get started.';
    playButton.disabled = true;
  }
  playButton.disabled = playButton.disabled || running;
  stopButton.hidden = !running;
  stopButton.disabled = !running;

  // Version dropdown for launching
  if (versions.length === 0) {
    versionSelect.replaceChildren();
    const option = document.createElement('option');
    option.value = '';
    option.textContent = 'No versions';
    option.disabled = true;
    versionSelect.append(option);
    return;
  }
  const previous = versionSelect.value;
  versionSelect.replaceChildren();
  for (const version of versions) {
    const option = document.createElement('option');
    option.value = version.id;
    option.textContent = `${version.id}${version.type && version.type !== 'release' ? ` · ${version.type}` : ''}`;
    versionSelect.append(option);
  }
  versionSelect.value = previous && versions.some((v) => v.id === previous) ? previous : (versions.find((v) => v.type === 'release')?.id || versions[0].id);
}

function renderProgress() {
  const percent = clamp(progress.percent || 0, 0, 100);
  el('progressMessage').textContent = progress.message || 'Ready';
  el('progressPercent').textContent = percent > 0 ? `${Math.round(percent)}%` : '';
  el('progressBar').value = percent;
  if (progress.error) setError(progress.error);
  else if (progress.phase === 'error') setError(progress.message || 'Something went wrong.');
}

function renderAccounts() {
  const select = el('accountSelect');
  const previous = select.value || accounts.find((account) => account.selected)?.id || '';
  select.replaceChildren();

  const none = document.createElement('option');
  none.value = '';
  none.textContent = accounts.length ? 'Choose account' : 'No accounts';
  select.append(none);
  for (const account of accounts) {
    const option = document.createElement('option');
    option.value = account.id;
    option.textContent = `${account.username} · ${account.type === 'elyby' ? 'Ely.by' : 'Offline'}`;
    select.append(option);
  }
  select.value = accounts.some((account) => account.id === previous) ? previous : (accounts.find((account) => account.selected)?.id || '');

  const list = el('accountList');
  list.replaceChildren();
  if (accounts.length === 0) {
    const empty = document.createElement('p');
    empty.className = 'account-empty';
    empty.textContent = 'No profiles yet. Add an offline or Ely.by profile.';
    list.append(empty);
    return;
  }

  for (const account of accounts) {
    const row = document.createElement('div');
    row.className = `account-row${account.selected ? ' selected' : ''}`;

    if (account.skinURL) {
      const skin = document.createElement('img');
      skin.className = 'skin';
      skin.src = account.skinURL;
      skin.alt = '';
      skin.loading = 'lazy';
      row.append(skin);
    } else {
      const placeholder = document.createElement('span');
      placeholder.className = 'skin';
      placeholder.setAttribute('aria-hidden', 'true');
      row.append(placeholder);
    }

    const copy = document.createElement('span');
    copy.className = 'account-name';
    const name = document.createElement('strong');
    name.textContent = account.username;
    const type = document.createElement('small');
    type.textContent = `${account.type === 'elyby' ? 'Ely.by' : 'Offline'}${account.cached ? ' · cached' : ''}`;
    copy.append(name, type);
    row.append(copy);

    const remove = document.createElement('button');
    remove.type = 'button';
    remove.className = 'secondary small';
    remove.textContent = 'Remove';
    remove.addEventListener('click', async () => {
      try {
        await invoke('RemoveAccount', account.id);
        await refreshAccounts();
        render();
      } catch (error) { setError(error.message); }
    });
    row.append(remove);
    list.append(row);
  }
}

function renderLogs(lines = logs) {
  logs = Array.isArray(lines) ? lines : [];
  const output = el('logOutput');
  if (logs.length === 0) {
    output.textContent = 'Waiting for launcher and Minecraft output…';
    return;
  }
  output.textContent = logs.map(formatLogLine).join('\n');
  output.scrollTop = output.scrollHeight;
}

function formatLogLine(line) {
  const time = line.time ? new Date(line.time).toLocaleTimeString() : '';
  const stream = line.stream ? `[${line.stream}] ` : '';
  return `${time ? `${time} ` : ''}${stream}${line.text || ''}`;
}

function renderVersionOptions() {
  const select = el('versionSelect');
  const previous = select.value;
  select.replaceChildren();

  if (versions.length === 0) {
    const option = document.createElement('option');
    option.value = '';
    option.textContent = 'No versions available';
    select.append(option);
    return;
  }

  for (const version of versions) {
    const option = document.createElement('option');
    option.value = version.id;
    option.textContent = `${version.id}${version.type && version.type !== 'release' ? ` · ${version.type}` : ''}`;
    select.append(option);
  }
  select.value = previous && versions.some((version) => version.id === previous) ? previous : (versions.find((version) => version.type === 'release')?.id || versions[0].id);
}

async function refreshInstances() {
  instances = await invoke('ListInstances');
  if (!instances.some((instance) => instance.id === selectedID)) selectedID = instances[0]?.id || '';
}

async function refreshAccounts() {
  accounts = await invoke('ListAccounts');
}

async function refreshProgress() {
  progress = await invoke('GetProgress');
}

async function refreshLogs() {
  renderLogs(await invoke('GetLogs'));
}

async function loadVersions() {
  try {
    const result = await invoke('ListVersions');
    versions = Array.isArray(result.versions) ? result.versions : [];
    renderVersionOptions();
    renderLaunch();
  } catch (error) {
    versions = [];
    renderVersionOptions();
    renderLaunch();
  }
}

el('newInstanceButton').addEventListener('click', () => {
  const form = el('createForm');
  form.hidden = !form.hidden;
  if (!form.hidden) el('instanceName').focus();
});

el('cancelCreate').addEventListener('click', () => { el('createForm').hidden = true; });

el('createForm').addEventListener('submit', async (event) => {
  event.preventDefault();
  setError('');
  const form = event.currentTarget;
  const accountType = el('accountTypeSelect').value;
  const matchingAccount = accounts.find((account) => account.id === el('accountSelect').value && account.type === accountType)
    || accounts.find((account) => account.type === accountType);
  const request = {
    name: el('instanceName').value.trim(),
    version: el('versionSelect').value,
    ram: clamp(el('ramInput').value, 512, 32768),
    accountType,
    accountID: matchingAccount?.id || '',
  };
  if (!request.name) { setError('Instance name is required.'); return; }
  if (!request.version) { setError('Choose a Minecraft version. Connect once to fetch the version list.'); return; }

  try {
    const created = await invoke('CreateInstance', request);
    selectedID = created.id;
    await refreshInstances();
    render();
    form.reset();
    el('ramInput').value = 2048;
    el('createForm').hidden = true;
  } catch (error) { setError(error.message); }
});

el('playButton').addEventListener('click', async () => {
  if (!selectedID || running) return;
  setError('');
  try {
    await invoke('Play', selectedID);
    running = true;
    progress = { phase: 'prepare', message: 'Preparing instance', percent: 0, instanceID: selectedID };
    render();
  } catch (error) { setError(error.message); }
});

el('stopButton').addEventListener('click', async () => {
  if (!selectedID) return;
  try { await invoke('Stop', selectedID); } catch (error) { setError(error.message); }
});

el('accountsButton').addEventListener('click', async () => {
  setError('', 'elybyError');
  await refreshAccounts();
  renderAccounts();
  el('accountsDialog').showModal();
});
el('closeAccounts').addEventListener('click', () => el('accountsDialog').close());

el('accountSelect').addEventListener('change', async () => {
  const id = el('accountSelect').value;
  if (!id) return;
  try { await invoke('SelectAccount', id); await refreshAccounts(); render(); } catch (error) { setError(error.message); }
});

el('offlineForm').addEventListener('submit', async (event) => {
  event.preventDefault();
  try {
    await invoke('AddOfflineAccount', el('offlineUsername').value.trim());
    event.currentTarget.reset();
    await refreshAccounts();
    render();
  } catch (error) { setError(error.message); }
});

el('elybyForm').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const passwordInput = el('elybyPassword');
  const request = { username: el('elybyUsername').value.trim(), password: passwordInput.value };
  passwordInput.value = ''; // Never retain password in the DOM after submitting.
  setError('', 'elybyError');
  try {
    await invoke('AddElyByAccount', request);
    request.password = '';
    form.reset();
    await refreshAccounts();
    render();
  } catch (error) { setError(error.message, 'elybyError'); } finally { passwordInput.value = ''; request.password = ''; }
});

el('clearLog').addEventListener('click', async () => {
  try { await invoke('ClearLogs'); } catch { /* local clear fallback */ }
  renderLogs([]);
});

listen('launcher:progress', (event) => {
  const value = eventData(event);
  progress = value;
  const phase = value.phase || '';
  if (['idle', 'error', 'stopped'].includes(phase)) running = false;
  else if (value.instanceID === selectedID || phase !== 'idle') running = phase !== 'idle' && phase !== 'error' && phase !== 'stopped';
  render();
});
listen('launcher:log', async () => { try { await refreshLogs(); } catch { /* polling fallback */ } });
listen('launcher:instances', async () => { try { await refreshInstances(); render(); } catch { /* polling fallback */ } });
listen('launcher:accounts', async () => { try { await refreshAccounts(); render(); } catch { /* polling fallback */ } });
listen('launcher:status', () => renderProgress());

try {
  await refreshAccounts();
  await refreshInstances();
  await refreshProgress();
  render();
  renderLogs([]);
  await loadVersions();
} catch (error) { setError(error.message); renderLogs([]); }

setInterval(async () => {
  try {
    await refreshProgress();
    await refreshLogs();
    renderProgress();
    if (!document.hidden) renderLaunch();
  } catch { /* preserve last known output when a call is temporarily unavailable */ }
}, 1000);
