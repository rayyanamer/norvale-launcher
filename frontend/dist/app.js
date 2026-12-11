let runtime = {};
try {
  runtime = await import('/wails/runtime.js');
} catch (error) {
  console.warn('Wails runtime is not available in this browser preview.', error);
}

const Call = runtime.Call || globalThis.wails?.Call || globalThis.window?.wails?.Call;
const Events = runtime.Events || globalThis.wails?.Events || globalThis.window?.wails?.Events;
const Dialogs = runtime.Dialogs || globalThis.wails?.Dialogs || globalThis.window?.wails?.Dialogs;

const SERVICE = 'norvale-launcher/internal/launcher.Service';

const el = (id) => document.getElementById(id);
const clamp = (value, min, max) => Math.max(min, Math.min(max, Number(value) || min));

let instances = [];
let accounts = [];
let versions = [];
let installedVersions = [];
let selectedID = '';
let progress = { phase: 'idle', message: 'Ready', current: 0, total: 0, percent: 0 };
let running = false;
let logs = [];
let currentView = 'installations';
let instanceSearch = '';
let instanceFilter = 'all';
let wallpapers = [];
let currentWallpaper = 'mojang-java';
let savedWorlds = [];
let appInfo = { name: 'Norvale Launcher', version: '0.1.0' };
let latestRelease = '';
let launchGamePathInstanceID = '';
let settings = { defaultRAM:2048, javaPath:'', downloadWorkers:12, showReleases:true, showSnapshots:true, clearLogsOnLaunch:false, animations:true, defaultModLoader:'vanilla' };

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

function textElement(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  node.textContent = text;
  return node;
}

function render() {
  renderInstances();
  renderLaunch();
  renderAccounts();
  renderProgress();
  renderLogs();
  renderWallpapers();
  renderView();
  renderSettings();
}

function selectedInstance() { return instances.find((item) => item.id === selectedID); }

function renderInstances() {
  const list=el('instanceList');list.replaceChildren();const query=instanceSearch.trim().toLowerCase();
  const filtered=instances.filter((instance)=>{
    const loader=instance.modLoader||'vanilla';const profile=instance.accountType||'offline';
    if(query && !`${instance.name||''} ${instance.version||''} ${loader} ${profile} ${instance.gamePath||''}`.toLowerCase().includes(query))return false;
    if(instanceFilter==='all')return true;if(instanceFilter==='custom')return !!instance.gamePath;if(instanceFilter==='offline'||instanceFilter==='elyby')return profile===instanceFilter;return loader===instanceFilter;
  });

  el('instanceCount').textContent=`${instances.length} ${instances.length===1?'instance':'instances'}`;el('instanceFilteredCount').textContent=filtered.length===instances.length?'All shown':`${filtered.length} matching`;
  const stats=el('instanceStats');stats.replaceChildren();for(const [label,value] of [['Instances',instances.length],['Fabric',instances.filter((i)=>(i.modLoader||'vanilla')==='fabric').length],['Quilt',instances.filter((i)=>(i.modLoader||'vanilla')==='quilt').length],['Custom paths',instances.filter((i)=>!!i.gamePath).length],['Ely.by',instances.filter((i)=>i.accountType==='elyby').length]]){const stat=document.createElement('div');stat.className='instance-stat';stat.append(textElement('strong','',String(value)),textElement('span','',label));stats.append(stat);}

  if(instances.length===0){list.append(textElement('p','instance-empty','No instances yet. Create one above.'));return;}if(filtered.length===0){list.append(textElement('p','instance-empty','No matching instances.'));return;}
  for(const instance of filtered){
    const item=document.createElement('button');item.type='button';item.className=`instance-item${instance.id===selectedID?' selected':''}`;item.dataset.id=instance.id;
    const icon=document.createElement('span');icon.className='instance-icon';icon.setAttribute('aria-hidden','true');const block=document.createElement('img');block.src='./assets/minecraft-crafting-table-front.png';block.alt='';icon.append(block);
    const copy=document.createElement('span');copy.className='instance-copy';copy.append(textElement('strong','',instance.name||'Instance'));
    const profile=instance.accountType==='elyby'?'Ely.by':'Offline';const loader=instance.modLoader==='fabric'?'Fabric':instance.modLoader==='quilt'?'Quilt':'Vanilla';const location=instance.gamePath?'Custom path':'Isolated';
    copy.append(textElement('small','',`${instance.version} · ${instance.ram||2048} MB · ${profile}`));copy.append(textElement('small','instance-secondary',`${loader} · ${location}`));
    const check=document.createElement('span');check.className='instance-check';check.setAttribute('aria-hidden','true');const checkIcon=document.createElement('img');checkIcon.src=instance.id===selectedID?'./assets/minecraft-checkbox-selected.png':'./assets/minecraft-checkbox.png';checkIcon.alt='';check.append(checkIcon);
    item.append(icon,copy,check);item.addEventListener('click',async()=>{selectedID=instance.id;render();try{await invoke('SelectInstance',instance.id);}catch(error){setError(error.message);}});list.append(item);
  }
}

function renderLaunch() {
  const instance = selectedInstance();
  const heading = el('launchHeading');
  const copy = el('launchCopy');
  const versionSelect = el('launchVersionSelect');
  const playButton = el('playButton');
  const stopButton = el('stopButton');
  const loader = instance?.modLoader || 'vanilla';
  const loaderLabel = loader === 'fabric' ? 'Fabric' : loader === 'quilt' ? 'Quilt' : 'Vanilla';

  if (instance) {
    heading.textContent = instance.name;
    copy.textContent = `${instance.version} · ${instance.ram || 2048} MB · ${instance.accountType === 'elyby' ? 'Ely.by' : 'Offline'} · ${loaderLabel}`;
  } else { heading.textContent='Choose an instance'; copy.textContent='Create or select a world, or press Play for Quick Play.'; }
  playButton.disabled=running; stopButton.hidden=!running; stopButton.disabled=!running;
  el('versionLabel').textContent=instance ? instance.name : 'Minecraft';
  el('gamePathDisplay').textContent=instance?.gamePath || 'Isolated per instance';
  el('profileDisplay').textContent=instance ? `${instance.accountType === 'elyby' ? 'Ely.by' : 'Offline'}${instance.accountID ? ' · explicit' : ' · automatic'}` : 'Offline';
  el('memoryDisplay').textContent=instance ? `${instance.ram || 2048} MB` : '—';
  el('modLoaderDisplay').textContent=instance ? `${loaderLabel}${instance.modLoaderVersion ? ` · ${instance.modLoaderVersion}` : ''}` : 'Vanilla';

  if (launchGamePathInstanceID !== selectedID) { el('launchGamePath').value=instance?.gamePath || ''; launchGamePathInstanceID=selectedID; }
  el('launchModLoaderSelect').value=loader; el('launchModLoaderVersion').value=instance?.modLoaderVersion || '';

  // Only versions whose official client + metadata are cached/downloaded appear
  // here. Full available versions remain in the instance maker for new downloads.
  if (installedVersions.length===0) { versionSelect.replaceChildren(); const option=document.createElement('option');option.value='';option.textContent='No downloaded versions';option.disabled=true;versionSelect.append(option);return; }
  const previous=installedVersions.some((v)=>v.id===instance?.version)?instance.version:versionSelect.value; versionSelect.replaceChildren();
  for(const version of installedVersions){const option=document.createElement('option');option.value=version.id;option.textContent=`${version.id}${version.type && version.type !== 'release' ? ` · ${version.type}` : ''}`;versionSelect.append(option);}
  versionSelect.value=previous && installedVersions.some((v)=>v.id===previous)?previous:(installedVersions.find((v)=>v.type==='release')?.id || installedVersions[0].id);
}

function renderProgress() {
  const percent = clamp(progress.percent || 0, 0, 100);
  el('progressMessage').textContent = progress.message || 'Ready';
  el('progressPercent').textContent = percent > 0 ? `${Math.round(percent)}%` : '';
  el('progressBar').value = percent;
  if (progress.error) setError(progress.error);
  else if (progress.phase === 'error') setError(progress.message || 'Something went wrong.');
}

const SKIN_HEAD_FALLBACK = './assets/minecraft-player-head.png';

async function renderSkinHead(image, source) { image.src=SKIN_HEAD_FALLBACK; if(!source)return; try{const head=await invoke('RenderSkinHead',source);if(head)image.src=head;}catch{/* local Steve-head fallback; no full skin */} }

function renderAccounts() {
  const selected = accounts.find((account) => account.selected);
  el('accountName').textContent = selected?.username || 'No profile';
  el('accountKind').textContent = selected
    ? `${selected.type === 'elyby' ? 'Ely.by' : 'Offline'}${selected.cached ? ' · cached' : ''}`
    : 'Add a profile';
  const avatar = el('accountAvatar'); renderSkinHead(avatar,selected?.skinURL);

  const select = el('accountSelect');
  const previous = select.value || selected?.id || '';
  if (select) {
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
    select.value = accounts.some((account) => account.id === previous) ? previous : (selected?.id || '');
  }

  renderInstanceAccounts(selected);

  const list = el('accountList');
  list.replaceChildren();
  if (accounts.length === 0) {
    list.append(textElement('p', 'account-empty', 'No profiles yet. Add an offline or Ely.by profile.'));
    return;
  }

  for (const account of accounts) {
    const row = document.createElement('div');
    row.className = `account-row${account.selected ? ' selected' : ''}`;

    const skin = document.createElement('img'); skin.className='skin';skin.alt='';skin.loading='lazy';renderSkinHead(skin,account.skinURL);row.append(skin);

    const copy = document.createElement('span');
    copy.className = 'account-name';
    copy.append(textElement('strong', '', account.username));
    copy.append(textElement('small', '', `${account.type === 'elyby' ? 'Ely.by' : 'Offline'}${account.cached ? ' · cached' : ''}`));
    row.append(copy);

    const choose = document.createElement('button');
    choose.type = 'button';
    choose.className = 'secondary small';
    choose.textContent = account.selected ? 'Selected' : 'Use';
    choose.disabled = account.selected;
    choose.addEventListener('click', async () => {
      try { await invoke('SelectAccount', account.id); await refreshAccounts(); render(); } catch (error) { setError(error.message); }
    });
    row.append(choose);

    const remove = document.createElement('button');
    remove.type = 'button';
    remove.className = 'secondary small';
    remove.textContent = 'Remove';
    remove.addEventListener('click', async () => {
      try { await invoke('RemoveAccount', account.id); await refreshAccounts(); render(); } catch (error) { setError(error.message); }
    });
    row.append(remove);
    list.append(row);
  }
}

function renderInstanceAccounts(selectedAccount) {
  const select = el('instanceAccountSelect');
  if (!select) return;
  const previous = select.value;
  const type = el('accountTypeSelect')?.value || 'offline';
  const matching = accounts.filter((account) => account.type === type);
  select.replaceChildren();
  const automatic = document.createElement('option');
  automatic.value = '';
  automatic.textContent = matching.length ? 'Automatic' : `No ${type === 'elyby' ? 'Ely.by' : 'Offline'} profiles`;
  select.append(automatic);
  for (const account of matching) {
    const option = document.createElement('option');
    option.value = account.id;
    option.textContent = `${account.username}${account.selected ? ' · selected' : ''}`;
    select.append(option);
  }
  select.value = matching.some((account) => account.id === previous) ? previous : (matching.find((account) => account.id === selectedAccount?.id)?.id || '');
}

function renderLogs(lines = logs) {
  logs = Array.isArray(lines) ? lines : [];
  const output = el('logOutput');
  output.textContent = logs.length ? logs.map(formatLogLine).join('\n') : 'Waiting for launcher and Minecraft output…';
  output.scrollTop = output.scrollHeight;
  el('logCount').textContent = `${logs.length} ${logs.length === 1 ? 'line' : 'lines'}`;
}

function formatLogLine(line) {
  const time = line.time ? new Date(line.time).toLocaleTimeString() : '';
  const stream = line.stream ? `[${line.stream}] ` : '';
  return `${time ? `${time} ` : ''}${stream}${line.text || ''}`;
}

function renderWallpapers() {
  const grid = el('wallpaperGrid');
  if (!grid) return;
  grid.replaceChildren();
  for (const wallpaper of wallpapers) {
    const choice = document.createElement('button');
    choice.type = 'button';
    choice.className = `wallpaper-choice${wallpaper.id === currentWallpaper ? ' selected' : ''}`;
    choice.title = wallpaper.name;
    choice.setAttribute('aria-label', `Background: ${wallpaper.name}`);
    choice.setAttribute('aria-pressed', wallpaper.id === currentWallpaper ? 'true' : 'false');

    const image = document.createElement('img');
    image.src = `./assets/${wallpaper.thumbnail}`;
    image.alt = '';
    image.loading = 'lazy';
    choice.append(image, textElement('span', '', wallpaper.name.replace(/^Panorama · /, '')));
    choice.addEventListener('click', async () => {
      try { await invoke('SetWallpaper', wallpaper.id); currentWallpaper = wallpaper.id; applyWallpaper(); renderWallpapers(); } catch (error) { setError(error.message); }
    });
    grid.append(choice);
  }
}

function applyWallpaper() {
  const wallpaper = wallpapers.find((item) => item.id === currentWallpaper) || wallpapers[0];
  if (!wallpaper) return;
  document.documentElement.dataset.wallpaper = wallpaper.id;
  document.documentElement.style.setProperty('--wallpaper-image', `url("./assets/${wallpaper.path}")`);
}

function renderSettings() {
  const set=(id,value)=>{const node=el(id);if(node){if(node.type==='checkbox')node.checked=!!value;else node.value=value??'';}};
  set('settingDefaultRAM',settings.defaultRAM||2048);set('settingJavaPath',settings.javaPath||'');set('settingDownloadWorkers',settings.downloadWorkers||12);set('settingShowReleases',settings.showReleases!==false);set('settingShowSnapshots',settings.showSnapshots!==false);set('settingClearLogsOnLaunch',!!settings.clearLogsOnLaunch);set('settingAnimations',settings.animations!==false);set('settingDefaultModLoader',settings.defaultModLoader||'vanilla');
  document.documentElement.dataset.animations=settings.animations===false?'off':'on';
}

function renderView() {
  const home = currentView === 'installations';
  const auxiliaryView = ['realms','skins','patchNotes'].includes(currentView);
  el('settingsHome').hidden = !home;
  el('auxiliaryPanel').hidden = !auxiliaryView;
  el('wallpaperPanel').hidden = currentView !== 'wallpaper';
  el('consolePanel').hidden = currentView !== 'console';
  document.querySelectorAll('#settingsDialog .nav-tab').forEach((tab) => {
    const active=tab.dataset.view===currentView; tab.classList.toggle('active',active); tab.setAttribute('aria-selected',active?'true':'false');
  });
}

function renderAuxiliary() {
  renderView(); if(!['realms','skins','patchNotes'].includes(currentView)) return;
  const content=el('auxiliaryContent');content.replaceChildren();
  if(currentView==='realms')renderRealms(content);else if(currentView==='skins')renderSkins(content);else if(currentView==='patchNotes')renderPatchNotes(content);
}

function renderRealms(content) {
  el('auxiliaryTitle').textContent = 'Realms';
  el('auxiliaryCount').textContent = `${savedWorlds.length} saved ${savedWorlds.length === 1 ? 'world' : 'worlds'}`;
  const note = document.createElement('div');
  note.className = 'auxiliary-note';
  note.append(textElement('strong', '', 'Your worlds'), textElement('p', '', 'Saved worlds across instances. Mojang Realms isn’t connected; local multiplayer worlds launch from your instance.'));
  content.append(note);
  if (savedWorlds.length === 0) { content.append(textElement('p', 'account-empty', 'No saved worlds yet. Create a world in an instance, then return here.')); return; }
  for (const world of savedWorlds) {
    const row = document.createElement('button');
    row.type = 'button';
    row.className = 'auxiliary-row';
    row.append(textElement('strong', '', world.name));
    row.append(textElement('small', '', `${world.instanceName}${world.lastPlayed ? ` · ${new Date(world.lastPlayed).toLocaleDateString()}` : ''}`));
    row.addEventListener('click', async () => { selectedID = world.instanceID; currentView='installations'; render(); try { await invoke('SelectInstance', world.instanceID); } catch (error) { setError(error.message); } });
    content.append(row);
  }
}

function renderSkins(content) {
  el('auxiliaryTitle').textContent = 'Skins';
  el('auxiliaryCount').textContent = `${accounts.length} ${accounts.length === 1 ? 'profile' : 'profiles'}`;
  const note = document.createElement('div');
  note.className = 'auxiliary-note';
  note.append(textElement('strong', '', 'Profile skins'), textElement('p', '', 'Ely.by profiles use authlib-injector and their Ely.by skin. Offline profiles use the default Minecraft skin.'));
  content.append(note);
  if (accounts.length === 0) { content.append(textElement('p', 'account-empty', 'No profiles. Add an Offline or Ely.by profile.')); return; }
  const grid = document.createElement('div');
  grid.className = 'skin-grid';
  for (const account of accounts) {
    const card = document.createElement('button');
    card.type = 'button';
    card.className = `skin-card${account.selected ? ' selected' : ''}`;
    const image=document.createElement('img');image.alt='';image.loading='lazy';renderSkinHead(image,account.skinURL);card.append(image);
    card.append(textElement('strong', '', account.username));
    card.append(textElement('small', '', account.type === 'elyby' ? 'Ely.by' : 'Offline'));
    card.addEventListener('click', async () => { try { await invoke('SelectAccount', account.id); await refreshAccounts(); render(); renderAuxiliary(); } catch(error){ setError(error.message); } });
    grid.append(card);
  }
  content.append(grid);
  const manage = document.createElement('button');
  manage.type='button'; manage.className='primary'; manage.textContent='Manage accounts';
  manage.addEventListener('click', () => el('accountsButton').click());
  content.append(manage);
}

function renderPatchNotes(content) {
  el('auxiliaryTitle').textContent = 'Patch Notes';
  el('auxiliaryCount').textContent = `${appInfo.name || 'Norvale Launcher'} ${appInfo.version || ''}`;
  const appNote = document.createElement('article');
  appNote.className = 'patch-note';
  appNote.append(textElement('h3', '', 'Norvale Launcher'));
  appNote.append(textElement('p', '', 'Offline-first instance management, custom game directories, verified Minecraft downloads, Ely.by profiles, selectable wallpapers, reworked composed layout, and live console output.'));
  appNote.append(textElement('small', 'muted', `Version ${appInfo.version || '0.1.0'}`));
  content.append(appNote);

  const releases = versions.filter((version) => version.type === 'release').slice(0, 30);
  if (releases.length === 0) { content.append(textElement('p','account-empty','No Minecraft version notes cached. Connect once to fetch versions.')); return; }
  for (const version of releases) {
    const note = document.createElement('article'); note.className='patch-note';
    note.append(textElement('h3','',version.id));
    note.append(textElement('p','',version.type === 'release' ? 'Minecraft Java Edition release.' : version.type || 'Minecraft version'));
    if (version.releaseTime) note.append(textElement('small','muted',new Date(version.releaseTime).toLocaleDateString()));
    content.append(note);
  }
}

function renderVersionOptions() {
  const select=el('versionSelect');const previous=select.value;select.replaceChildren();
  const allowed=versions.filter((version)=>(version.type!=='release' || settings.showReleases!==false) && (version.type!=='snapshot' || settings.showSnapshots!==false));
  if(allowed.length===0){const option=document.createElement('option');option.value='';option.textContent='No versions available';option.disabled=true;select.append(option);return;}
  for(const version of allowed){const option=document.createElement('option');option.value=version.id;option.textContent=`${version.id}${version.type && version.type !== 'release' ? ` · ${version.type}` : ''}`;select.append(option);}
  select.value=previous && allowed.some((version)=>version.id===previous)?previous:(allowed.find((version)=>version.type==='release')?.id || allowed[0].id);
}

async function refreshInstances() {
  instances = (await invoke('ListInstances')) || [];
  if (!instances.some((instance) => instance.id === selectedID)) selectedID = instances[0]?.id || '';
}

async function refreshAccounts() { accounts = (await invoke('ListAccounts')) || []; }
async function refreshInstalledVersions() { installedVersions=(await invoke('ListInstalledVersions')) || []; }
async function refreshProgress() { progress = await invoke('GetProgress'); }
async function refreshLogs() { renderLogs((await invoke('GetLogs')) || []); }

async function refreshWallpapers() {
  wallpapers = (await invoke('ListWallpapers')) || [];
  currentWallpaper = (await invoke('GetWallpaper')) || currentWallpaper || 'mojang-java';
  applyWallpaper(); renderWallpapers();
}

async function refreshAuxiliary() {
  if (currentView === 'realms') savedWorlds = (await invoke('ListSavedWorlds')) || [];
  renderAuxiliary();
}

async function loadVersions() {
  try {
    const result=await invoke('ListVersions');versions=Array.isArray(result.versions)?result.versions:[];latestRelease=result.latestRelease||versions.find((version)=>version.type==='release')?.id||'';
    await refreshInstalledVersions();renderVersionOptions();renderLaunch();renderAuxiliary();
  }catch(error){versions=[];await refreshInstalledVersions().catch(()=>{installedVersions=[];});renderVersionOptions();renderLaunch();renderAuxiliary();}
}

async function updateSelectedInstance(patch) {
  const instance=selectedInstance(); if(!instance || running) return;
  const request = {
    id: instance.id,
    name: instance.name || 'Instance',
    version: instance.version || '',
    ram: instance.ram || 2048,
    accountType: instance.accountType || 'offline',
    accountID: instance.accountID || '',
    gamePath: instance.gamePath || '',
    ...patch,
  };
  const updated=await invoke('UpdateInstance',request); await refreshInstances(); render(); return updated;
}

async function startPlaying(instanceID) {
  if (!instanceID || running) return;
  setError('');
  try {
    if(settings.clearLogsOnLaunch){try{await invoke('ClearLogs');renderLogs([]);}catch{/* optional */}}
    await invoke('Play', instanceID);
    running=true; progress={phase:'prepare',message:'Preparing instance',percent:0,instanceID}; render();
  } catch(error){ setError(error.message); }
}

async function chooseDirectory(targetID) {
  if(!Dialogs?.OpenFile){ setError('Folder picker is unavailable; enter a custom game path manually.'); return; }
  try {
    const current=el(targetID).value || '';
    const choices=await Dialogs.OpenFile({ Title:'Choose custom game directory', Message:'Choose a Minecraft game directory', ButtonText:'Choose', Directory:current, CanChooseDirectories:true, CanChooseFiles:false, CanCreateDirectories:true });
    const chosen=(Array.isArray(choices)?choices[0]:choices) || '';
    if(chosen){ el(targetID).value=chosen; }
  } catch(error){ setError(error.message); }
}

el('newInstanceButton').addEventListener('click',()=>{ const form=el('createForm'); form.hidden=!form.hidden; if(!form.hidden) el('instanceName').focus(); });
el('cancelCreate').addEventListener('click',()=>{el('createForm').hidden=true;});
el('accountTypeSelect').addEventListener('change',renderInstanceAccounts);
el('browseGamePath').addEventListener('click',()=>chooseDirectory('instanceGamePath'));
el('browseLaunchGamePath').addEventListener('click',()=>chooseDirectory('launchGamePath'));

el('createForm').addEventListener('submit',async(event)=>{
  event.preventDefault(); setError('');
  const form=event.currentTarget; const accountType=el('accountTypeSelect').value; const explicitAccountID=el('instanceAccountSelect').value;
  const matchingAccount=accounts.find((account)=>account.id===explicitAccountID && account.type===accountType) || accounts.find((account)=>account.type===accountType && account.selected) || accounts.find((account)=>account.type===accountType);
  const request={
    name:el('instanceName').value.trim(), version:el('versionSelect').value, ram:clamp(el('ramInput').value,512,32768), accountType, accountID:matchingAccount?.id || explicitAccountID || '', gamePath:el('instanceGamePath').value.trim(), modLoader:el('modLoaderSelect').value, modLoaderVersion:el('modLoaderVersionInput').value.trim(),
  };
  if(!request.name){setError('Instance name is required.');return;}
  if(!request.version){setError('Choose a Minecraft version. Connect once to fetch the version list.');return;}
  try{
    const created=await invoke('CreateInstance',request); selectedID=created.id; launchGamePathInstanceID=''; await refreshInstances(); render(); form.reset(); el('ramInput').value=2048; el('createForm').hidden=true;
  }catch(error){setError(error.message);}
});

el('launchVersionSelect').addEventListener('change',async(event)=>{ try{await updateSelectedInstance({version:event.currentTarget.value});}catch(error){setError(error.message);} });

el('applyGamePath').addEventListener('click',async()=>{ if(!selectedID)return; try{ await invoke('SetInstanceGamePath',selectedID,el('launchGamePath').value.trim()); launchGamePathInstanceID=''; await refreshInstances(); render(); }catch(error){setError(error.message);} });
el('resetGamePath').addEventListener('click',async()=>{ if(!selectedID)return; try{ await invoke('SetInstanceGamePath',selectedID,''); launchGamePathInstanceID=''; await refreshInstances(); render(); }catch(error){setError(error.message);} });
el('applyModLoader').addEventListener('click',async()=>{ if(!selectedID)return; try{ await invoke('SetInstanceModLoader',selectedID,el('launchModLoaderSelect').value,el('launchModLoaderVersion').value.trim()); await refreshInstances(); render(); }catch(error){setError(error.message);} });

el('playButton').addEventListener('click',()=>el('quickPlayButton').click());
el('stopButton').addEventListener('click',async()=>{if(!selectedID)return;try{await invoke('Stop',selectedID);}catch(error){setError(error.message);}});

el('quickPlayButton').addEventListener('click',async()=>{
  if(running)return;
  let id=selectedID;
  try{
    if(!id){
      const version=el('launchVersionSelect').value || el('versionSelect').value || latestRelease || versions.find((v)=>v.type==='release')?.id || versions[0]?.id; if(!version){setError('Choose a Minecraft version. Connect once to fetch versions.');return;}
      const accountType='offline'; const matching=accounts.find((a)=>a.type===accountType && a.selected)||accounts.find((a)=>a.type===accountType);
      const created=await invoke('CreateInstance',{name:'Quick Play',version,ram:2048,accountType,accountID:matching?.id||'',gamePath:''}); id=created.id; selectedID=id; await refreshInstances(); render();
    }
    await startPlaying(id);
  }catch(error){setError(error.message);}
});

el('instanceManagerButton').addEventListener('click',()=>{ el('instanceDialog').showModal(); render(); renderInstances(); renderLaunch(); });
el('closeInstances').addEventListener('click',()=>el('instanceDialog').close());
el('instanceSearch').addEventListener('input',(event)=>{instanceSearch=event.currentTarget.value;renderInstances();});
el('instanceFilter').addEventListener('change',(event)=>{instanceFilter=event.currentTarget.value;renderInstances();});
el('gameFolderButton').addEventListener('click',async()=>{ try{ await invoke('OpenGameFolder',selectedID); }catch(error){setError(error.message);} });
el('settingsButton').addEventListener('click',()=>{ currentView='installations'; el('settingsDialog').showModal(); render(); renderAuxiliary(); renderWallpapers(); renderLogs(); });
el('closeSettings').addEventListener('click',()=>el('settingsDialog').close());

el('accountsButton').addEventListener('click',async()=>{setError('','elybyError');try{await refreshAccounts();renderAccounts();}catch(error){setError(error.message);}el('accountsDialog').showModal();});
el('closeAccounts').addEventListener('click',()=>el('accountsDialog').close());
el('accountSelect').addEventListener('change',async()=>{const id=el('accountSelect').value;if(!id)return;try{await invoke('SelectAccount',id);await refreshAccounts();render();renderAuxiliary();}catch(error){setError(error.message);}});

el('offlineForm').addEventListener('submit',async(event)=>{event.preventDefault();try{await invoke('AddOfflineAccount',el('offlineUsername').value.trim());event.currentTarget.reset();await refreshAccounts();render();renderAuxiliary();}catch(error){setError(error.message);}});
el('elybyForm').addEventListener('submit',async(event)=>{
  event.preventDefault(); const form=event.currentTarget; const passwordInput=el('elybyPassword'); const request={username:el('elybyUsername').value.trim(),password:passwordInput.value}; passwordInput.value=''; setError('','elybyError');
  try{await invoke('AddElyByAccount',request);request.password='';form.reset();await refreshAccounts();render();renderAuxiliary();}catch(error){setError(error.message,'elybyError');}finally{passwordInput.value='';request.password='';}
});

el('clearLog').addEventListener('click',async()=>{try{await invoke('ClearLogs');}catch{ /* local clear fallback */ }renderLogs([]);});

function readSettingsForm(){
  return {...settings,
    defaultRAM:clamp(el('settingDefaultRAM').value,512,32768),javaPath:el('settingJavaPath').value.trim(),downloadWorkers:clamp(el('settingDownloadWorkers').value,4,32),
    showReleases:el('settingShowReleases').checked,showSnapshots:el('settingShowSnapshots').checked,clearLogsOnLaunch:el('settingClearLogsOnLaunch').checked,animations:el('settingAnimations').checked,defaultModLoader:el('settingDefaultModLoader').value,
  };
}
async function saveSettings(){try{settings=await invoke('SetSettings',readSettingsForm()) || readSettingsForm();render();renderVersionOptions();renderLaunch();setError('','elybyError');}catch(error){setError(error.message);}}
el('settingsForm').addEventListener('submit',(event)=>{event.preventDefault();saveSettings();});
el('advancedSettingsForm').addEventListener('submit',(event)=>{event.preventDefault();saveSettings();});
el('resetSettings').addEventListener('click',async()=>{try{settings=await invoke('ResetSettings') || settings;render();renderVersionOptions();renderLaunch();}catch(error){setError(error.message);}});
el('browseJavaPath').addEventListener('click',async()=>{if(!Dialogs?.OpenFile){setError('File picker unavailable; enter the Java executable path.');return;}try{const choices=await Dialogs.OpenFile({Title:'Choose Java executable',ButtonText:'Choose',CanChooseFiles:true,CanChooseDirectories:false,CanCreateDirectories:false,Directory:el('settingJavaPath').value || ''});const chosen=(Array.isArray(choices)?choices[0]:choices)||'';if(chosen){el('settingJavaPath').value=chosen;}}catch(error){setError(error.message);}});

document.querySelectorAll('.nav-tab').forEach((tab)=>{tab.addEventListener('click',async()=>{currentView=tab.dataset.view||'installations';render();try{await refreshAuxiliary();}catch(error){setError(error.message);}});});

// Window chrome intentionally uses native OS title-bar controls; no custom
// minimize/maximize/close buttons are rendered inside the app.

listen('launcher:progress',(event)=>{const value=eventData(event);progress=value;const phase=value.phase||'';if(['idle','error','stopped'].includes(phase))running=false;else if(value.instanceID===selectedID||phase!=='idle')running=phase!=='idle'&&phase!=='error'&&phase!=='stopped';render();});
listen('launcher:log',async()=>{try{await refreshLogs();}catch{/* polling fallback */}});
listen('launcher:instances',async()=>{try{await refreshInstances();render();}catch{/* polling fallback */}});
listen('launcher:accounts',async()=>{try{await refreshAccounts();render();renderAuxiliary();}catch{/* polling fallback */}});
listen('launcher:status',()=>renderProgress());

try{
  appInfo=await invoke('GetAppInfo') || appInfo;
  settings=await invoke('GetSettings') || settings;
  await refreshAccounts(); await refreshInstances(); await refreshProgress(); await refreshWallpapers(); render(); renderLogs((await invoke('GetLogs')) || []); await loadVersions();
}catch(error){setError(error.message);renderLogs([]);render();}

setInterval(async()=>{try{await refreshProgress();await refreshLogs();renderProgress();if(!document.hidden){renderLaunch();renderView();}}catch{/* preserve last known output when a call is temporarily unavailable */}},1000);
