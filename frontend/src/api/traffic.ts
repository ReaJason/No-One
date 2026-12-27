import type { ApiTransport } from './transport.ts';
import type { TrafficProfile, TrafficProfilePreview } from '../types.ts';

export function createTrafficApi(t: ApiTransport) {
  return {
    listTrafficProfiles: () =>
      t.req<{ traffic_profiles: TrafficProfile[] }>('/api/traffic-profiles'),
    createTrafficProfile: (trafficProfile: TrafficProfile) =>
      t.req<{ traffic_profile: TrafficProfile }>('/api/traffic-profiles', {
        method: 'POST',
        body: JSON.stringify(trafficProfile),
      }),
    updateTrafficProfile: (id: string, trafficProfile: TrafficProfile) =>
      t.req<{ traffic_profile: TrafficProfile }>(
        `/api/traffic-profiles/${encodeURIComponent(id)}`,
        {
          method: 'PATCH',
          body: JSON.stringify(trafficProfile),
        }
      ),
    updateTrafficProfilePassword: (id: string, body: { password?: string; rotate?: boolean }) =>
      t.req<{ traffic_profile: TrafficProfile }>(
        `/api/traffic-profiles/${encodeURIComponent(id)}/password`,
        {
          method: 'PATCH',
          body: JSON.stringify(body),
        }
      ),
    deleteTrafficProfile: (id: string) =>
      t.req<{ ok: boolean }>(`/api/traffic-profiles/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      }),
    previewTrafficProfile: (body: {
      traffic_profile?: TrafficProfile;
      traffic_profile_id?: string;
      sample?: string;
    }) =>
      t.req<TrafficProfilePreview>('/api/traffic-profiles/preview', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
  };
}
