import apiClient from './client';

export interface PublicPageSettings {
  published: boolean;
  url?: string;
  access_key?: string;
  has_password: boolean;
  allow_subpages: boolean;
}

export interface UpdatePublicPageSettings {
  password?: string;
  clear_password?: boolean;
  allow_subpages?: boolean;
}

export interface PublicPageInfo {
  access_key: string;
  requires_password: boolean;
  unlocked: boolean;
}

export interface PublicPageView {
  id?: string;
  title: string;
  icon?: string;
  cover_url?: string;
  content: string;
  allow_subpages: boolean;
  is_root: boolean;
  full_page: boolean;
  icon_large: boolean;
  cover_offset: number;
  breadcrumb: Array<{
    id: string;
    title: string;
  }>;
  databases?: Record<string, PublicDatabaseData>;
}

export interface PublicDatabaseData {
  title: string;
  icon?: string;
  default_view_id: string;
  views: PublicDatabaseViewData[];
}

export interface PublicDatabaseViewData {
  id: string;
  type: string;
  name: string;
  icon?: string;
  view_markdown: string;
  columns: import('./databases').DatabaseColumn[];
  rows: Array<{
    id: string;
    values: Record<string, string>;
  }>;
}

export class PublicPageApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string) {
    super(code);
    this.name = 'PublicPageApiError';
    this.status = status;
    this.code = code;
  }
}

async function publicRequest<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api${path}`, {
    credentials: 'same-origin',
    ...init,
    headers: {
      ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
      ...init?.headers,
    },
  });
  if (!response.ok) {
    let code = 'request_failed';
    try {
      const payload = await response.json();
      code = payload?.error || code;
    } catch {
      // The status code is enough when a proxy returns a non-JSON error.
    }
    throw new PublicPageApiError(response.status, code);
  }
  return response.json() as Promise<T>;
}

export const publicationApi = {
  get: async (spaceSlug: string, pageId: string): Promise<PublicPageSettings> => {
    const response = await apiClient.get<PublicPageSettings>(
      `/spaces/${spaceSlug}/pages/${pageId}/publication`,
    );
    return response.data;
  },

  update: async (
    spaceSlug: string,
    pageId: string,
    data: UpdatePublicPageSettings,
  ): Promise<PublicPageSettings> => {
    const response = await apiClient.put<PublicPageSettings>(
      `/spaces/${spaceSlug}/pages/${pageId}/publication`,
      data,
    );
    return response.data;
  },

  unpublish: async (spaceSlug: string, pageId: string): Promise<void> => {
    await apiClient.delete(`/spaces/${spaceSlug}/pages/${pageId}/publication`);
  },
};

export const publicPagesApi = {
  getInfo: (accessKey: string): Promise<PublicPageInfo> => (
    publicRequest<PublicPageInfo>(`/public-pages/${encodeURIComponent(accessKey)}`)
  ),

  unlock: (accessKey: string, password: string): Promise<{ unlocked: boolean }> => (
    publicRequest(`/public-pages/${encodeURIComponent(accessKey)}/unlock`, {
      method: 'POST',
      body: JSON.stringify({ password }),
    })
  ),

  getContent: (accessKey: string, pageId?: string): Promise<PublicPageView> => {
    const path = pageId
      ? `/public-pages/${encodeURIComponent(accessKey)}/pages/${encodeURIComponent(pageId)}/content`
      : `/public-pages/${encodeURIComponent(accessKey)}/content`;
    return publicRequest<PublicPageView>(path);
  },
};
