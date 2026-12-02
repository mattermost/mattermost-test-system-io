import * as React from 'react';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import {
  ChevronLeft,
  ChevronRight,
  ExternalLink,
  X,
  ZoomIn,
  Download,
  Image as ImageIcon,
} from 'lucide-react';
import { Dialog, DialogPortal, DialogOverlay } from './dialog';
import { cn } from '@/lib/utils';
import type { TestAttachment } from '@/types';

interface ScreenshotGalleryProps {
  screenshots: TestAttachment[];
  className?: string;
}

/** Get the image URL from attachment, or null if s3_key is absent/missing. */
function getImageUrl(attachment: TestAttachment): string | null {
  if (attachment.missing || !attachment.s3_key) {
    return null;
  }
  return `/files/${attachment.s3_key}`;
}

/** Get filename from path */
function getFilename(attachment: TestAttachment): string {
  return attachment.path.split('/').pop() ?? 'screenshot.png';
}

export const ScreenshotGallery = React.memo(function ScreenshotGallery({
  screenshots,
  className,
}: ScreenshotGalleryProps) {
  const [isOpen, setIsOpen] = React.useState(false);
  const [currentIndex, setCurrentIndex] = React.useState(0);

  const openLightbox = React.useCallback((index: number) => {
    setCurrentIndex(index);
    setIsOpen(true);
  }, []);

  const closeLightbox = React.useCallback(() => {
    setIsOpen(false);
  }, []);

  const goToPrevious = React.useCallback(() => {
    setCurrentIndex((prev) => (prev === 0 ? screenshots.length - 1 : prev - 1));
  }, [screenshots.length]);

  const goToNext = React.useCallback(() => {
    setCurrentIndex((prev) => (prev === screenshots.length - 1 ? 0 : prev + 1));
  }, [screenshots.length]);

  // Keyboard navigation
  React.useEffect(() => {
    if (!isOpen) return;

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'ArrowLeft') {
        e.preventDefault();
        goToPrevious();
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        goToNext();
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, goToPrevious, goToNext]);

  const currentScreenshot = screenshots[currentIndex];
  const currentImageUrl = currentScreenshot ? getImageUrl(currentScreenshot) : null;

  return (
    <>
      {/* Thumbnail Grid */}
      <div className={cn('flex flex-wrap gap-2', className)}>
        {screenshots.map((screenshot, idx) => {
          const imageUrl = getImageUrl(screenshot);
          return (
            <button
              key={idx}
              type="button"
              onClick={() => openLightbox(idx)}
              className="group relative cursor-pointer rounded focus-visible:outline-2 focus-visible:outline-blue-500"
            >
              {imageUrl ? (
                <img
                  src={imageUrl}
                  alt={`Screenshot ${idx + 1}`}
                  className="h-24 w-auto rounded border border-gray-200 object-cover transition-all hover:border-blue-500 hover:shadow-md dark:border-gray-700 dark:hover:border-blue-400"
                  loading="lazy"
                />
              ) : (
                <div
                  aria-label={`Screenshot ${idx + 1} unavailable`}
                  className="flex h-24 w-32 flex-col items-center justify-center gap-1 rounded border border-dashed border-gray-300 bg-gray-50 px-2 text-center text-xs text-gray-500 dark:border-gray-700 dark:bg-gray-800 dark:text-gray-400"
                >
                  <ImageIcon className="h-5 w-5" aria-hidden="true" />
                  <span>Unavailable</span>
                </div>
              )}
              <div className="absolute inset-0 flex items-center justify-center rounded bg-black/0 transition-colors group-hover:bg-black/20">
                <ZoomIn
                  className="h-6 w-6 text-white opacity-0 drop-shadow-lg transition-opacity group-hover:opacity-100"
                  aria-hidden="true"
                />
              </div>
            </button>
          );
        })}
      </div>

      {/* Lightbox Dialog */}
      <Dialog open={isOpen} onOpenChange={setIsOpen}>
        <DialogPortal>
          <DialogOverlay className="overflow-hidden overscroll-contain bg-black/90" />
          <BaseDialog.Popup
            aria-label="Screenshot viewer"
            className="fixed inset-0 z-50 flex items-center justify-center overscroll-contain focus:outline-none"
            onClick={(e) => {
              if (e.target === e.currentTarget) {
                closeLightbox();
              }
            }}
          >
            {/* Close button */}
            <BaseDialog.Close
              type="button"
              onClick={closeLightbox}
              className="absolute right-4 top-4 z-50 rounded-full bg-black/50 p-2 text-white transition-colors hover:bg-black/70 focus-visible:outline-2 focus-visible:outline-white"
              aria-label="Close"
            >
              <X className="h-6 w-6" aria-hidden="true" />
            </BaseDialog.Close>

            {/* Navigation: Previous */}
            {screenshots.length > 1 && (
              <button
                type="button"
                onClick={goToPrevious}
                className="absolute left-4 top-1/2 z-50 -translate-y-1/2 rounded-full bg-black/50 p-2 text-white transition-colors hover:bg-black/70 focus-visible:outline-2 focus-visible:outline-white"
                aria-label="Previous screenshot"
              >
                <ChevronLeft className="h-8 w-8" aria-hidden="true" />
              </button>
            )}

            {/* Navigation: Next */}
            {screenshots.length > 1 && (
              <button
                type="button"
                onClick={goToNext}
                className="absolute right-4 top-1/2 z-50 -translate-y-1/2 rounded-full bg-black/50 p-2 text-white transition-colors hover:bg-black/70 focus-visible:outline-2 focus-visible:outline-white"
                aria-label="Next screenshot"
              >
                <ChevronRight className="h-8 w-8" aria-hidden="true" />
              </button>
            )}

            {/* Main Image */}
            <div className="flex max-h-[85vh] max-w-[90vw] flex-col items-center">
              {currentScreenshot &&
                (currentImageUrl ? (
                  <img
                    src={currentImageUrl}
                    alt={`Screenshot ${currentIndex + 1}`}
                    className="max-h-[75vh] max-w-full rounded-lg object-contain shadow-2xl"
                  />
                ) : (
                  <div className="flex h-64 w-80 flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-gray-600 bg-gray-900/80 px-4 text-center text-sm text-gray-300">
                    <ImageIcon className="h-8 w-8" aria-hidden="true" />
                    <span>Screenshot unavailable ({getFilename(currentScreenshot)})</span>
                  </div>
                ))}

              {/* Bottom bar with info and actions */}
              <div className="mt-4 flex items-center gap-4 rounded-lg bg-black/60 px-4 py-2 text-white">
                <div className="flex items-center gap-2">
                  <ImageIcon className="h-4 w-4" aria-hidden="true" />
                  <span className="text-sm font-medium kpi-tabular">
                    {currentIndex + 1} / {screenshots.length}
                  </span>
                </div>
                <div className="flex items-center gap-2">
                  {currentScreenshot && currentImageUrl && (
                    <>
                      <a
                        href={currentImageUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="rounded p-1.5 transition-colors hover:bg-white/20 focus-visible:outline-2 focus-visible:outline-white"
                        aria-label="Open screenshot in new tab"
                      >
                        <ExternalLink className="h-4 w-4" aria-hidden="true" />
                      </a>
                      <a
                        href={currentImageUrl}
                        download={getFilename(currentScreenshot)}
                        className="rounded p-1.5 transition-colors hover:bg-white/20 focus-visible:outline-2 focus-visible:outline-white"
                        aria-label="Download screenshot"
                      >
                        <Download className="h-4 w-4" aria-hidden="true" />
                      </a>
                    </>
                  )}
                </div>
              </div>
            </div>

            {/* Keyboard hint */}
            <div className="absolute bottom-4 left-1/2 -translate-x-1/2 text-xs text-gray-300">
              Use <kbd className="rounded bg-gray-700 px-1.5 py-0.5 font-mono">←</kbd>{' '}
              <kbd className="rounded bg-gray-700 px-1.5 py-0.5 font-mono">→</kbd> to navigate •{' '}
              <kbd className="rounded bg-gray-700 px-1.5 py-0.5 font-mono">Esc</kbd> to close
            </div>
          </BaseDialog.Popup>
        </DialogPortal>
      </Dialog>
    </>
  );
});
