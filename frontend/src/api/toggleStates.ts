import apiClient from './client';

export type ToggleStateMap = Record<string, boolean>;

export const toggleStatesApi = {
  list: async (spaceSlug: string, pageId: string): Promise<ToggleStateMap> => {
    const response = await apiClient.get<ToggleStateMap>(
      `/spaces/${spaceSlug}/pages/${pageId}/toggle-states`,
      { timeout: 3000 },
    );
    return response.data || {};
  },

  update: async (
    spaceSlug: string,
    pageId: string,
    blockId: string,
    expanded: boolean,
  ): Promise<void> => {
    await apiClient.put(
      `/spaces/${spaceSlug}/pages/${pageId}/toggle-states/${encodeURIComponent(blockId)}`,
      { expanded },
      { timeout: 5000 },
    );
  },
};
