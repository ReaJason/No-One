import type { ApiTransport } from './transport.ts';
import type { RelayPipelineSpec, RelayTestRunPayload, RelayTestRunResult } from '../types.ts';

export function createRelayApi(t: ApiTransport) {
  return {
    listRelayPipelines: () =>
      t.req<{ relay_pipelines: RelayPipelineSpec[] }>('/api/relay-pipelines'),
    createRelayPipeline: (pipeline: RelayPipelineSpec) =>
      t.req<{ relay_pipeline: RelayPipelineSpec }>('/api/relay-pipelines', {
        method: 'POST',
        body: JSON.stringify(pipeline),
      }),
    updateRelayPipeline: (id: string, pipeline: RelayPipelineSpec) =>
      t.req<{ relay_pipeline: RelayPipelineSpec }>(
        `/api/relay-pipelines/${encodeURIComponent(id)}`,
        {
          method: 'PUT',
          body: JSON.stringify(pipeline),
        }
      ),
    deleteRelayPipeline: (id: string) =>
      t.req<{ ok: boolean }>(`/api/relay-pipelines/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      }),
    importRelayPipeline: (pipeline: RelayPipelineSpec) =>
      t.req<{ relay_pipeline: RelayPipelineSpec }>('/api/relay-pipelines/import', {
        method: 'POST',
        body: JSON.stringify(pipeline),
      }),
    testRelayPipeline: (body: RelayTestRunPayload, signal?: AbortSignal) =>
      t.req<{ result: RelayTestRunResult }>('/api/relay-pipelines/test', {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
  };
}
