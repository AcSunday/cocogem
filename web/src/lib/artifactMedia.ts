import {
  artifactFileURL,
  type Artifact,
  type Source,
} from "../api/client";
import {
  artifactFileMediaKind,
  collectMentionedMediaIds,
  filterMediaSources,
  sourceMediaKind,
  type MediaKind,
  type MediaPreview,
  type MediaURLOverride,
} from "./fileRefs";

export type ArtifactFileItem = NonNullable<Artifact["files"]>[number];

export type MediaEvidenceItem = MediaPreview & {
  id: string;
  size?: number;
};

export type ArtifactMediaContext = {
  mediaSources: Source[];
  visualSources: Source[];
  mediaUrls: Map<string, MediaURLOverride>;
  mentionedIds: Set<string>;
  unmentionedMedia: MediaEvidenceItem[];
  allMediaFiles: MediaEvidenceItem[];
  downloadFiles: ArtifactFileItem[];
};

function syntheticSourceForArtifactFile(
  artifact: Artifact,
  file: ArtifactFileItem,
  kind: MediaKind,
): Source {
  return {
    id: file.source_id,
    workspace_id: "",
    thread_id: artifact.thread_id,
    run_id: artifact.run_id,
    kind,
    title: file.name,
    url: "",
    path: file.name,
    start_line: 0,
    end_line: 0,
    sha256: file.sha256,
    content: "",
    truncated: false,
    captured_at: artifact.created_at,
    media_type: file.media_type,
  };
}

export function buildArtifactMediaContext(
  artifact: Artifact,
  extraSources: Source[] = [],
  options?: { includeAutoInline?: boolean },
): ArtifactMediaContext {
  const mediaUrls = new Map<string, MediaURLOverride>();
  const allMediaFiles: MediaEvidenceItem[] = [];
  const downloadFiles: ArtifactFileItem[] = [];
  const extraByID = new Map(extraSources.map((source) => [source.id, source]));
  const artifactMediaSources: Source[] = [];
  const addedSourceIDs = new Set<string>();

  for (const file of artifact.files ?? []) {
    const inlineUrl = artifactFileURL(
      artifact.id,
      artifact.version,
      file.source_id,
      { inline: true },
    );
    const downloadUrl = artifactFileURL(
      artifact.id,
      artifact.version,
      file.source_id,
    );
    mediaUrls.set(file.source_id, { src: inlineUrl, downloadUrl });

    const kind = artifactFileMediaKind(file);
    if (!kind) {
      downloadFiles.push(file);
      continue;
    }

    allMediaFiles.push({
      id: file.source_id,
      kind,
      src: inlineUrl,
      downloadUrl,
      title: file.name,
      mimeType: file.media_type || undefined,
      sourceId: file.source_id,
      path: file.name,
      size: file.size,
    });

    if (!addedSourceIDs.has(file.source_id)) {
      addedSourceIDs.add(file.source_id);
      const existing = extraByID.get(file.source_id);
      if (existing) {
        artifactMediaSources.push({
          ...existing,
          kind: sourceMediaKind(existing) ? existing.kind : kind,
          title: existing.title || file.name,
          path: existing.path || file.name,
          media_type: existing.media_type || file.media_type,
        });
      } else {
        artifactMediaSources.push(
          syntheticSourceForArtifactFile(artifact, file, kind),
        );
      }
    }
  }

  const mediaSources: Source[] = [...artifactMediaSources];
  for (const source of extraSources) {
    if (!addedSourceIDs.has(source.id)) {
      addedSourceIDs.add(source.id);
      mediaSources.push(source);
    }
  }

  const visualSources = filterMediaSources(mediaSources);
  const mentionedIds = new Set<string>();
  const collectOptions = {
    includeAutoInline: options?.includeAutoInline ?? true,
    numberedSources: visualSources,
  };

  if (artifact.type !== "data_chart" && artifact.body) {
    for (const id of collectMentionedMediaIds(
      artifact.body,
      mediaSources,
      collectOptions,
    )) {
      mentionedIds.add(id);
    }
  }

  for (const finding of artifact.findings ?? []) {
    if (!finding.detail) continue;
    for (const id of collectMentionedMediaIds(
      finding.detail,
      mediaSources,
      collectOptions,
    )) {
      mentionedIds.add(id);
    }
  }

  const unmentionedMedia = allMediaFiles.filter(
    (item) => !mentionedIds.has(item.id),
  );

  return {
    mediaSources,
    visualSources,
    mediaUrls,
    mentionedIds,
    unmentionedMedia,
    allMediaFiles,
    downloadFiles,
  };
}
