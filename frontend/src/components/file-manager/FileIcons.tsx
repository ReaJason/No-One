import type { ComponentType } from 'react';

import type { TranslateFn } from '@/lib/i18n';

type IconProps = {
  className?: string;
};

type FileTypeIconKind =
  | 'excel'
  | 'gif'
  | 'html'
  | 'jpg'
  | 'mp3'
  | 'pdf'
  | 'png'
  | 'ppt'
  | 'psd'
  | 'txt'
  | 'unknown'
  | 'video'
  | 'word'
  | 'zip';

const FILE_ICON_EXTENSION_GROUPS: Record<Exclude<FileTypeIconKind, 'unknown'>, string[]> = {
  excel: ['xls', 'xlsx', 'xlsm', 'xlsb', 'csv', 'tsv', 'ods'],
  gif: ['gif'],
  html: [
    'html',
    'htm',
    'xml',
    'css',
    'scss',
    'less',
    'js',
    'jsx',
    'mjs',
    'cjs',
    'ts',
    'tsx',
    'json',
    'yaml',
    'yml',
    'toml',
    'java',
    'jsp',
    'jspx',
    'cs',
    'go',
    'py',
    'rs',
    'php',
    'rb',
    'vue',
    'sh',
    'bash',
    'zsh',
    'ps1',
    'bat',
    'sql',
  ],
  jpg: ['jpg', 'jpeg', 'jpe', 'jfif', 'avif', 'heic', 'heif'],
  mp3: ['mp3', 'wav', 'flac', 'aac', 'ogg', 'm4a', 'wma', 'mid', 'midi', 'opus'],
  pdf: ['pdf'],
  png: ['png', 'apng', 'bmp', 'ico', 'webp', 'svg', 'tif', 'tiff'],
  ppt: ['ppt', 'pptx', 'pps', 'ppsx', 'key', 'odp'],
  psd: ['psd', 'psb', 'ai', 'eps', 'fig', 'sketch', 'xd'],
  txt: ['txt', 'text', 'log', 'md', 'markdown', 'rtf', 'ini', 'conf', 'cfg', 'properties', 'env'],
  video: ['mp4', 'm4v', 'mov', 'avi', 'mkv', 'webm', 'flv', 'wmv', 'mpeg', 'mpg', '3gp', 'm2ts'],
  word: ['doc', 'docx', 'dot', 'dotx', 'odt', 'wps'],
  zip: ['zip', 'rar', '7z', 'tar', 'gz', 'tgz', 'bz2', 'xz', 'jar', 'war', 'ear', 'apk', 'ipa'],
};

const FILE_ICON_EXTENSION_MAP = new Map<string, FileTypeIconKind>(
  Object.entries(FILE_ICON_EXTENSION_GROUPS).flatMap(([kind, extensions]) =>
    extensions.map((ext) => [ext, kind as FileTypeIconKind])
  )
);

export function getFileExtension(fileName = ''): string {
  const baseName = fileName.replace(/\\/g, '/').split('/').pop() ?? '';
  const dotIndex = baseName.lastIndexOf('.');
  if (dotIndex <= 0 || dotIndex === baseName.length - 1) return '';
  return baseName.slice(dotIndex + 1).toLowerCase();
}

export function inferFileTypeLabel(name: string, entryType: string, t: TranslateFn): string {
  if (entryType === 'dir') return t('fm.type_folder');
  if (entryType === 'symlink') return t('fm.type_symlink');
  const ext = getFileExtension(name);
  if (!ext) return t('fm.type_file');
  if (FILE_ICON_EXTENSION_GROUPS.html.includes(ext)) return t('fm.type_code');
  if (
    ['txt', 'text', 'log', 'md', 'markdown', 'ini', 'conf', 'cfg', 'properties', 'env'].includes(
      ext
    )
  ) {
    return ext === 'log' ? t('fm.type_log') : t('fm.type_text');
  }
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'bmp', 'ico', 'tif', 'tiff'].includes(ext)) {
    return t('fm.type_image');
  }
  if (FILE_ICON_EXTENSION_GROUPS.zip.includes(ext)) return t('fm.type_archive');
  if (FILE_ICON_EXTENSION_GROUPS.pdf.includes(ext)) return 'PDF';
  if (FILE_ICON_EXTENSION_GROUPS.excel.includes(ext)) return t('fm.type_sheet');
  if (FILE_ICON_EXTENSION_GROUPS.word.includes(ext)) return t('fm.type_document');
  if (FILE_ICON_EXTENSION_GROUPS.ppt.includes(ext)) return t('fm.type_slides');
  if (FILE_ICON_EXTENSION_GROUPS.mp3.includes(ext)) return t('fm.type_audio');
  if (FILE_ICON_EXTENSION_GROUPS.video.includes(ext)) return t('fm.type_video');
  if (['bin', 'exe', 'dll', 'so', 'dylib', 'class', 'o', 'dat', 'db', 'sqlite'].includes(ext)) {
    return t('fm.type_binary');
  }
  return ext.toUpperCase();
}

export const FolderIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M977.6 238.4c-9.6-9.6-21.6-14.4-33.6-14.4H472L366.4 118.4c-4-4-9.6-8-15.2-10.4-6.4-2.4-12-4-18.4-4H80c-12 0-24.8 4.8-33.6 14.4S32 140 32 152v280h960V272c0-12-4.8-24.8-14.4-33.6z"
      fill="#FFD766"
    />
    <path d="M944 912H80c-26.4 0-48-21.6-48-48V352h960v512c0 26.4-21.6 48-48 48z" fill="#FFAC33" />
  </svg>
);

export const FolderOpenIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M841.6 238.4c-9.6-9.6-21.6-14.4-33.6-14.4H432L326.4 118.4c-4-4-9.6-8-15.2-10.4-6.4-2.4-12-4-18.4-4H80c-12 0-24.8 4.8-33.6 14.4S32 140 32 152v712c0 12 4.8 24.8 14.4 33.6S68 912 80 912h728c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V272c0-12-4.8-24.8-14.4-33.6z"
      fill="#FFD766"
    />
    <path
      d="M858.4 877.6c-3.2 9.6-8.8 18.4-17.6 24.8-8.8 6.4-18.4 9.6-28.8 9.6H88.8c-14.4 0-28.8-6.4-38.4-19.2s-12-28.8-7.2-42.4l139.2-464c3.2-9.6 8.8-18.4 17.6-24.8 8.8-6.4 18.4-9.6 28.8-9.6h724c14.4 0 28.8 6.4 38.4 19.2 9.6 12.8 12 28.8 7.2 42.4l-140 464z"
      fill="#FFAC33"
    />
  </svg>
);

const PngIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M168 32c-12 0-24.8 4.8-33.6 14.4C124.8 55.2 120 68 120 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L648 32H168z"
      fill="#6CCBFF"
    />
    <path
      d="M920 304H696c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#C4EAFF"
    />
    <path
      d="M320 400h80v80H320zM480 400h80v80H480zM640 400h80v80H640zM400 480h80v80H400zM560 480h80v80H560zM400 640h80v80H400zM560 640h80v80H560zM320 560h80v80H320zM480 560h80v80H480zM640 560h80v80H640zM320 720h80v80H320zM480 720h80v80H480zM640 720h80v80H640z"
      fill="#FFFFFF"
    />
  </svg>
);

const PsdIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M168 32c-12 0-24.8 4.8-33.6 14.4C124.8 55.2 120 68 120 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L648 32H168z"
      fill="#8095FF"
    />
    <path
      d="M920 304H696c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#CCD5FF"
    />
    <path
      d="M504 550.4c4.8-2.4 10.4-4 16-4s11.2 1.6 16 4l184.8 107.2c4.8 2.4 8 8 8 13.6s-3.2 11.2-8 13.6L534.4 792.8c-4.8 2.4-10.4 4-16 4s-11.2-1.6-16-4L317.6 685.6c-4.8-2.4-8-8-8-13.6s3.2-11.2 8-13.6L504 550.4z"
      fill="#C0CAFF"
    />
    <path
      d="M504 390.4c4.8-2.4 10.4-4 16-4s11.2 1.6 16 4l184.8 107.2c4.8 2.4 8 8 8 13.6s-3.2 11.2-8 13.6L534.4 632.8c-4.8 2.4-10.4 4-16 4s-11.2-1.6-16-4L317.6 525.6c-4.8-2.4-8-8-8-13.6s3.2-11.2 8-13.6L504 390.4z"
      fill="#FFFFFF"
    />
  </svg>
);

const TxtIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#CBD5E1"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#94A3B8"
    />
    <path
      d="M264 376h208c13.6 0 24-10.4 24-24s-10.4-24-24-24H264c-13.6 0-24 10.4-24 24s10.4 24 24 24zM264 536h496c13.6 0 24-10.4 24-24s-10.4-24-24-24H264c-13.6 0-24 10.4-24 24s10.4 24 24 24zM760 648H264c-13.6 0-24 10.4-24 24s10.4 24 24 24h496c13.6 0 24-10.4 24-24s-10.4-24-24-24z"
      fill="#FFFFFF"
    />
  </svg>
);

const PptIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#FF8976"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#FFD0C8"
    />
    <path
      d="M385.6 385.6h176c70.4 0 92.8 47.2 92.8 97.6 0 48-28 96.8-92 96.8H445.6v120h-60V385.6z m60 145.6h96.8c34.4 0 52.8-10.4 52.8-47.2 0-38.4-24.8-48-48-48H445.6v95.2z"
      fill="#FFFFFF"
    />
  </svg>
);

const VideoIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path d="M80 34.4h864v960H80z" fill="#8095FF" />
    <path d="M176 112m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M176 352m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M176 592m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M176 832m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M864 112m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M864 352m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M864 592m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path d="M864 832m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
    <path
      d="M648 508L436 362.4c-4.8-3.2-11.2-4-16.8-0.8-5.6 3.2-8.8 8.8-8.8 14.4v290.4c0 5.6 3.2 11.2 8.8 14.4 5.6 3.2 12 2.4 16.8-0.8L648 533.6c4.8-2.4 7.2-8 7.2-12.8 0-4.8-3.2-9.6-7.2-12.8z"
      fill="#FFFFFF"
    />
  </svg>
);

const UnknownIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#CBD5E1"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#94A3B8"
    />
  </svg>
);

const ZipIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M944 944H80c-26.4 0-48-18.4-48-40.8V656h960v247.2c0 22.4-21.6 40.8-48 40.8z"
      fill="#5ACC9B"
    />
    <path
      d="M80 80h864c26.4 0 48 18.4 48 40.8V368H32V120.8c0-22.4 21.6-40.8 48-40.8z"
      fill="#6CCBFF"
    />
    <path d="M32 368h960v288H32z" fill="#FFD766" />
    <path d="M352 80h320v864H352z" fill="#FF5562" />
    <path
      d="M444 128h64v48h-64zM508 80h64v48h-64zM508 176h64v48h-64zM444 224h64v48h-64zM508 272h64v48h-64zM444 320h64v48h-64zM508 368h64v48h-64zM444 416h64v48h-64zM508 464h64v48h-64zM444 512h64v48h-64zM508 560h64v48h-64zM444 608h64v48h-64zM508 656h64v48h-64zM444 704h64v48h-64zM508 752h64v48h-64zM444 800h64v48h-64zM444 896h64v48h-64zM508 848h64v48h-64z"
      fill="#FFFFFF"
    />
  </svg>
);

const WordIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#6CCBFF"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#C4EAFF"
    />
    <path
      d="M280 385.6h64.8l64.8 244h0.8l71.2-244H544l72 244 65.6-244H744L648 700h-64.8L512 458.4h-0.8l-72 240.8h-64.8L280 385.6z"
      fill="#FFFFFF"
    />
  </svg>
);

const HtmlIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#FF8976"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#FFD0C8"
    />
    <path
      d="M421.6 564L304 610.4l117.6 46.4v36.8l-162.4-64.8V592l162.4-64.8v36.8zM538.4 457.6h36.8l-89.6 240h-36.8l89.6-240zM602.4 657.6L720 611.2l-117.6-46.4V528l162.4 64v37.6l-162.4 64.8v-36.8z"
      fill="#FFFFFF"
    />
  </svg>
);

const JpgIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#FF5562"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#FFBBC0"
    />
    <path
      d="M758.4 705.6L658.4 550.4c-3.2-4.8-8-7.2-13.6-7.2s-10.4 3.2-13.6 7.2l-53.6 83.2-120-194.4c-3.2-4.8-8-7.2-13.6-7.2s-10.4 3.2-13.6 7.2L265.6 705.6c-3.2 4.8-3.2 11.2 0 16 3.2 5.6 8 8 13.6 8h465.6c5.6 0 11.2-3.2 14.4-8 2.4-5.6 2.4-12-0.8-16z"
      fill="#FFFFFF"
    />
    <path d="M662.4 412m-40 0a40 40 0 1 0 80 0 40 40 0 1 0-80 0Z" fill="#FFFFFF" />
  </svg>
);

const Mp3Icon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#FF5562"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#FFBBC0"
    />
    <path
      d="M669.6 491.2c0-1.6 0.8-4 0-6.4V369.6c0-4.8-2.4-8.8-5.6-12-4-3.2-8-4-12.8-3.2l-250.4 70.4c-7.2 1.6-12 7.2-12 14.4v275.2c-9.6-4-20.8-6.4-32.8-6.4-8.8 0-17.6 0.8-26.4 3.2-40.8 11.2-66.4 43.2-58.4 72.8 6.4 23.2 30.4 37.6 60.8 37.6 8.8 0 17.6-1.6 26.4-3.2 36.8-10.4 60.8-36.8 60-63.2 0.8-1.6 0.8-3.2 0.8-5.6V570.4l220-61.6v136c-9.6-4-20.8-6.4-32.8-6.4-8.8 0-17.6 0.8-26.4 3.2-40.8 11.2-66.4 43.2-58.4 72.8 6.4 23.2 30.4 37.6 60.8 37.6 8.8 0 17.6-0.8 26.4-3.2 36-9.6 60-36 60-62.4 0.8-1.6 0.8-3.2 0.8-5.6V491.2z m-250.4 48v-53.6L639.2 424v53.6l-220 61.6z"
      fill="#FFFFFF"
    />
  </svg>
);

const PdfIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#FF5562"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#FFBBC0"
    />
    <path
      d="M696 843.2c-50.4 0-95.2-86.4-119.2-142.4-40-16.8-84-32-126.4-42.4-37.6 24.8-100.8 61.6-149.6 61.6-30.4 0-52-15.2-60-41.6-6.4-21.6-0.8-36.8 5.6-44.8 12.8-17.6 39.2-26.4 79.2-26.4 32 0 72.8 5.6 118.4 16.8 29.6-20.8 59.2-44.8 85.6-70.4-12-56-24.8-146.4 8-188 16-20 40.8-26.4 70.4-17.6 32.8 9.6 44.8 29.6 48.8 44.8 13.6 54.4-48.8 128-91.2 171.2 9.6 37.6 21.6 76.8 36.8 112.8C663.2 704 735.2 744 743.2 788c3.2 15.2-1.6 29.6-13.6 41.6-10.4 8.8-21.6 13.6-33.6 13.6z"
      fill="#FFFFFF"
    />
  </svg>
);

const ExcelIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#5ACC9B"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#BDEBD7"
    />
    <path
      d="M475.2 537.6l-108.8-152h75.2l71.2 108.8 74.4-108.8h72.8l-111.2 152 116.8 161.6h-76L511.2 584l-78.4 116h-74.4l116.8-162.4z"
      fill="#FFFFFF"
    />
  </svg>
);

const GifIcon = ({ className }: IconProps) => (
  <svg aria-hidden="true" className={className} focusable="false" viewBox="0 0 1024 1024">
    <path
      d="M160 32c-12 0-24.8 4.8-33.6 14.4S112 68 112 80v864c0 12 4.8 24.8 14.4 33.6 9.6 9.6 21.6 14.4 33.6 14.4h704c12 0 24.8-4.8 33.6-14.4 9.6-9.6 14.4-21.6 14.4-33.6V304L640 32H160z"
      fill="#5ACC9B"
    />
    <path
      d="M912 304H688c-12 0-24.8-4.8-33.6-14.4-9.6-8.8-14.4-21.6-14.4-33.6V32l272 272z"
      fill="#BDEBD7"
    />
    <path d="M640.8 644m-136 0a136 136 0 1 0 272 0 136 136 0 1 0-272 0Z" fill="#9CE0C3" />
    <path d="M512.8 596m-136 0a136 136 0 1 0 272 0 136 136 0 1 0-272 0Z" fill="#CDF0E1" />
    <path d="M384.8 540m-136 0a136 136 0 1 0 272 0 136 136 0 1 0-272 0Z" fill="#FFFFFF" />
  </svg>
);

const ICON_BY_KIND: Record<FileTypeIconKind, ComponentType<IconProps>> = {
  excel: ExcelIcon,
  gif: GifIcon,
  html: HtmlIcon,
  jpg: JpgIcon,
  mp3: Mp3Icon,
  pdf: PdfIcon,
  png: PngIcon,
  ppt: PptIcon,
  psd: PsdIcon,
  txt: TxtIcon,
  unknown: UnknownIcon,
  video: VideoIcon,
  word: WordIcon,
  zip: ZipIcon,
};

export const FileTypeIcon = ({
  className,
  fileName,
}: {
  className?: string;
  fileName?: string;
}) => {
  const kind = FILE_ICON_EXTENSION_MAP.get(getFileExtension(fileName)) ?? 'unknown';
  const Icon = ICON_BY_KIND[kind];
  return <Icon className={className} />;
};
