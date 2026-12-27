import assert from 'node:assert/strict';
import test from 'node:test';

import {
  PROCESS_CMD_KEYWORDS,
  PROCESS_SIGNATURES,
  SIGNATURE_CATEGORIES,
  analyzeProcessList,
  damerauEditDistance,
  extractProcessNameFromCommand,
  identifyProcess,
  localizedSignatureDesc,
  localizedSignatureName,
  localizedSignatureVendor,
  normalizeProcessName,
  resolveSignaturePlatform,
} from './processSignatures.ts';

test('signature database has complete bilingual metadata and valid categories', () => {
  assert.ok(PROCESS_SIGNATURES.length >= 570);
  assert.ok(PROCESS_CMD_KEYWORDS.length >= 14);

  for (const sig of PROCESS_SIGNATURES) {
    assert.ok(sig.match.length > 0, `signature ${sig.name} must have match tokens`);
    assert.ok(sig.cat in SIGNATURE_CATEGORIES, `unknown category ${sig.cat} for ${sig.name}`);
    assert.ok(sig.name.trim().length > 0);
    assert.ok(sig.desc.trim().length > 0);
    assert.ok(sig.descEn.trim().length > 0);

    const enName = localizedSignatureName(sig, 'en');
    const enVendor = localizedSignatureVendor(sig, 'en');
    const enDesc = localizedSignatureDesc(sig, 'en');
    assert.equal(/[\u4e00-\u9fff]/.test(enName), false, `EN name contains CJK: ${enName}`);
    assert.equal(/[\u4e00-\u9fff]/.test(enVendor), false, `EN vendor contains CJK: ${enVendor}`);
    assert.equal(/[\u4e00-\u9fff]/.test(enDesc), false, `EN desc contains CJK: ${enDesc}`);
  }
});

test('normalizeProcessName and extractProcessNameFromCommand handle Windows, Linux, kernel threads, and truncation', () => {
  assert.equal(normalizeProcessName('C:\\Windows\\System32\\MsMpEng.exe'), 'msmpeng');
  assert.equal(normalizeProcessName('[kworker/0:1]'), 'kworker/0:1');
  assert.equal(normalizeProcessName('StartMenuExperienceHost.e'), 'startmenuexperiencehost');
  assert.equal(normalizeProcessName('chrome.exe (2)'), 'chrome');
  assert.equal(normalizeProcessName('-bash'), 'bash');
  assert.equal(normalizeProcessName('sshd:'), 'sshd');
  assert.equal(normalizeProcessName('N/A'), '');

  assert.equal(
    extractProcessNameFromCommand(
      '"C:\\Program Files\\Palo Alto Networks\\Traps\\cyserver.exe" -s'
    ),
    'cyserver.exe'
  );
  assert.equal(
    extractProcessNameFromCommand(
      'C:\\Program Files\\NVIDIA Corporation\\NVIDIA Web Helper.exe --gpu'
    ),
    'NVIDIA Web Helper.exe'
  );
  assert.equal(
    extractProcessNameFromCommand('/usr/local/aegis/aegis_client/AliYunDun'),
    'AliYunDun'
  );
});

test('identifyProcess resolves exact, prefix, truncated signatures and command keywords', () => {
  // Exact Windows EDR
  const cortex = identifyProcess({ name: 'cyserver.exe' }, 'windows');
  assert.equal(cortex.signature?.name, 'Palo Alto Cortex XDR');
  assert.equal(cortex.signature?.cat, 'av');
  assert.equal(cortex.matchType, 'exact');

  // Exact domestic AV
  const huorong = identifyProcess({ name: 'HipsTray.exe' }, 'windows');
  assert.ok(huorong.signature);
  assert.equal(huorong.signature.name, '火绒安全');
  assert.equal(localizedSignatureName(huorong.signature, 'en'), 'Huorong Security');

  // Prefix match
  const sophos = identifyProcess({ name: 'SophosCustomHelper.exe' }, 'windows');
  assert.equal(sophos.signature?.cat, 'av');
  assert.equal(sophos.matchType, 'prefix');

  // 25-char tasklist truncation tolerance
  const truncated = identifyProcess({ name: 'Microsoft.AAD.BrokerPlugi' }, 'windows');
  assert.equal(truncated.signature?.name, 'Microsoft AAD Broker Plugin');
  assert.equal(truncated.matchType, 'truncated');

  // Cross-platform supplemental agents (AliYunDun / titanagent / nps / bun)
  const aliyun = identifyProcess({ command: '/usr/local/aegis/AliYunDun' }, 'linux');
  assert.equal(aliyun.signature?.vendor, '阿里云');

  const titan = identifyProcess({ name: 'titanagent' }, 'linux');
  assert.equal(titan.signature?.cat, 'av');

  const nps = identifyProcess({ name: 'npc.exe' }, 'windows');
  assert.equal(nps.signature?.cat, 'tunnel');

  // Command-line keyword scanning inside java/python hosts
  const burp = identifyProcess(
    { name: 'java', command: 'java -Xmx4g -jar /opt/tools/burpsuite_pro.jar' },
    'linux'
  );
  assert.equal(burp.signature?.name, 'Java 应用');
  assert.deepEqual(
    burp.cmdKeywords.map((kw) => kw.name),
    ['Burp Suite']
  );

  const sqlmap = identifyProcess(
    { name: 'python3', command: 'python3 /opt/sqlmap/sqlmap.py -u http://target' },
    'linux'
  );
  assert.deepEqual(
    sqlmap.cmdKeywords.map((kw) => kw.name),
    ['SQLMap']
  );
});

test('heuristic anomaly detection catches typosquatting, double extension, non-ASCII, suspect paths, and UNC paths', () => {
  assert.equal(damerauEditDistance('svch0st', 'svchost'), 1);
  assert.equal(damerauEditDistance('scvhost', 'svchost'), 1);

  const typo = identifyProcess({ name: 'svch0st.exe' }, 'windows');
  assert.equal(
    typo.heuristics.some((f) => f.code === 'typosquat' && f.target === 'svchost'),
    true
  );

  const knownNotTypo = identifyProcess({ name: 'svchost.exe' }, 'windows');
  assert.equal(knownNotTypo.heuristics.length, 0);

  const doubleExt = identifyProcess({ name: 'invoice.pdf.exe' }, 'windows');
  assert.equal(
    doubleExt.heuristics.some((f) => f.code === 'double_ext' && f.severity === 'high'),
    true
  );

  const nonAscii = identifyProcess({ name: 'svchоst.exe' }, 'windows'); // Cyrillic 'о'
  assert.equal(
    nonAscii.heuristics.some((f) => f.code === 'non_ascii' && f.severity === 'high'),
    true
  );

  const tempWin = identifyProcess(
    { name: 'beacon.exe', command: 'C:\\Users\\Public\\beacon.exe --connect' },
    'windows'
  );
  assert.equal(
    tempWin.heuristics.some((f) => f.code === 'suspect_path' && f.pathKind === 'public'),
    true
  );

  const devShm = identifyProcess({ name: 'agent', command: '/dev/shm/agent -d' }, 'linux');
  assert.equal(
    devShm.heuristics.some((f) => f.code === 'suspect_path' && f.pathKind === 'dev_shm'),
    true
  );

  const unc = identifyProcess(
    { name: 'payload.exe', command: '\\\\10.0.0.5\\share\\payload.exe' },
    'windows'
  );
  assert.equal(
    unc.heuristics.some((f) => f.code === 'unc_path'),
    true
  );
});

test('analyzeProcessList builds host findings and environment clues', () => {
  assert.equal(resolveSignaturePlatform('windows'), 'w');
  assert.equal(resolveSignaturePlatform('linux'), 'l');
  assert.equal(resolveSignaturePlatform(''), null);

  const { analysis } = analyzeProcessList(
    [
      { name: 'MsMpEng.exe', command: 'C:\\ProgramData\\Microsoft\\Windows Defender\\MsMpEng.exe' },
      {
        name: 'cyserver.exe',
        command: 'C:\\Program Files\\Palo Alto Networks\\Traps\\cyserver.exe',
      },
      { name: 'sqlservr.exe', command: 'C:\\Program Files\\Microsoft SQL Server\\sqlservr.exe' },
      { name: 'w3wp.exe', command: 'C:\\Windows\\System32\\inetsrv\\w3wp.exe' },
      { name: 'vmtoolsd.exe', command: 'C:\\Program Files\\VMware\\VMware Tools\\vmtoolsd.exe' },
      { name: 'rdpclip.exe', command: 'rdpclip.exe' },
      { name: 'CcmExec.exe', command: 'C:\\Windows\\CCM\\CcmExec.exe' },
      { name: 'svch0st.exe', command: 'C:\\Users\\Public\\svch0st.exe' },
    ],
    'windows'
  );

  assert.equal(analysis.totalCount, 8);
  assert.equal(analysis.identifiedCount, 7);
  assert.equal(analysis.suspiciousCount, 1);
  assert.equal((analysis.keyFindings.av ?? []).length, 2);
  assert.equal((analysis.keyFindings.db ?? []).length, 1);
  assert.equal((analysis.keyFindings.web ?? []).length, 1);
  assert.equal(analysis.hostClues.includes('domain'), true);
  assert.equal(analysis.hostClues.includes('rdp'), true);
  assert.equal(analysis.hostClues.includes('vm_guest'), true);
});
