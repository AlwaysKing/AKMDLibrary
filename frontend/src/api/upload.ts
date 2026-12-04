const DEFAULT_UPLOAD_IDLE_TIMEOUT_MS = 60_000;

export const uploadApi = {
  uploadWithProgress: async (
    file: File,
    options?: {
      onProgress?: (progress: number) => void;
      pageId?: string;
      spaceSlug?: string;
      idleTimeoutMs?: number;
    }
  ): Promise<{ path: string }> => {
    const formData = new FormData();
    formData.append('file', file);
    if (options?.pageId) {
      formData.append('page_id', options.pageId);
    }
    if (options?.spaceSlug) {
      formData.append('space_slug', options.spaceSlug);
    }

    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      const idleTimeoutMs = options?.idleTimeoutMs ?? DEFAULT_UPLOAD_IDLE_TIMEOUT_MS;
      let settled = false;
      let idleTimer: ReturnType<typeof setTimeout> | null = null;

      const clearIdleTimer = () => {
        if (idleTimer) {
          clearTimeout(idleTimer);
          idleTimer = null;
        }
      };
      const finish = (callback: () => void) => {
        if (settled) return;
        settled = true;
        clearIdleTimer();
        callback();
      };
      const resetIdleTimer = () => {
        if (settled) return;
        clearIdleTimer();
        idleTimer = setTimeout(() => {
          finish(() => reject(new Error('上传超时，请检查网络连接或文件大小')));
          xhr.abort();
        }, idleTimeoutMs);
      };

      xhr.upload.addEventListener('progress', (event) => {
        resetIdleTimer();
        if (!event.lengthComputable) return;
        const progress = Math.round((event.loaded / event.total) * 100);
        options?.onProgress?.(progress);
      });

      xhr.addEventListener('load', () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            const data = JSON.parse(xhr.responseText);
            finish(() => resolve(data));
          } catch (error) {
            finish(() => reject(error));
          }
        } else {
          const detail = String(xhr.responseText || '').trim();
          finish(() => reject(new Error(detail || `上传失败（HTTP ${xhr.status}）`)));
        }
      });

      xhr.addEventListener('error', () => {
        finish(() => reject(new Error('上传失败，请检查网络连接')));
      });
      xhr.addEventListener('abort', () => {
        finish(() => reject(new Error('上传已中止')));
      });
      xhr.open('POST', '/api/upload');

      const token = localStorage.getItem('token');
      if (token) {
        xhr.setRequestHeader('Authorization', `Bearer ${token}`);
      }

      resetIdleTimer();
      xhr.send(formData);
    });
  },

  upload: async (
    file: File,
    options?: { pageId?: string; spaceSlug?: string }
  ): Promise<{ path: string }> => {
    return uploadApi.uploadWithProgress(file, options);
  },
};
