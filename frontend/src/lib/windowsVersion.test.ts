import assert from 'node:assert/strict';
import test from 'node:test';

import { formatWindowsOsDisplayName } from './windowsVersion.ts';

test('maps Windows Server build numbers to readable product names', () => {
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows NT 6.3.9600.0',
      os_version: '6.3.9600',
      kernel_version: '9600',
    }),
    'Windows Server 2012 R2'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows 10.0.14393.0',
      os_version: '10.0.14393',
      kernel_version: '14393',
    }),
    'Windows Server 2016'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows 10.0.17763.0',
      os_version: '10.0.17763',
      kernel_version: '17763',
    }),
    'Windows Server 2019'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows 10.0.20348 ',
      os_version: '10.0.20348',
      kernel_version: '20348',
    }),
    'Windows Server 2022'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows 10.0.26100 ',
      os_version: '10.0.26100',
      kernel_version: '26100',
    }),
    'Windows Server 2025'
  );
});

test('parses Windows version text from PHP, Node.js and Java collectors', () => {
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows NT',
      os_version: '10.0 build 17763',
    }),
    'Windows Server 2019'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows_NT',
      os_version: '10.0.19045',
    }),
    'Windows 10 22H2'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows Server 2022 Datacenter',
      os_version: '10.0',
    }),
    'Windows Server 2022'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows 10.0.20348',
    }),
    'Windows Server 2022'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows Server 2008 R2 SP1',
      os_version: '6.1',
    }),
    'Windows Server 2008 R2 SP1'
  );
});

test('explicit client product names override ambiguous shared Windows builds', () => {
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows 11 Pro',
      os_version: '10.0.26100',
    }),
    'Windows 11 24H2'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows 10 Enterprise',
      os_version: '10.0.14393',
    }),
    'Windows 10 1607'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows 8.1',
      os_version: '6.3.9600',
    }),
    'Windows 8.1'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows 11',
      os_version: '10.0',
    }),
    'Windows 11'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows 10',
      os_version: '10.0.20348',
    }),
    'Windows Server 2022'
  );
});

test('maps legacy Windows releases and leaves non-Windows or unknown hosts untouched', () => {
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows NT',
      os_version: '6.3',
    }),
    'Windows Server 2012 R2'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows_NT',
      os_version: '6.1.7601',
    }),
    'Windows Server 2008 R2 SP1'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Windows NT',
      os_version: '5.2.3790',
    }),
    'Windows Server 2003'
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'windows',
      os_name: 'Microsoft Windows NT 6.3.99999.0',
      os_version: '6.3.99999',
      kernel_version: '99999',
    }),
    null
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'linux',
      os_name: 'Linux',
      os_version: '6.8.0',
    }),
    null
  );
  assert.equal(
    formatWindowsOsDisplayName({
      os_family: 'darwin',
      os_name: 'Darwin',
      os_version: '24.0.0',
    }),
    null
  );
  assert.equal(formatWindowsOsDisplayName({}), null);
  assert.equal(formatWindowsOsDisplayName(null), null);
});
