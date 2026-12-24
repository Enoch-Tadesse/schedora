import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router-dom";

import { Button } from "../../components/Button";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { bookingApi, type PublicReview } from "../../lib/bookingApi";
import { formatDate } from "../../lib/format";
import { messages } from "../../lib/messages";

function Review({ review }: { review: PublicReview }) {
  return (
    <li className="list__main">
      <strong>{review.rating === null ? messages.providerDidNotAttend : `${review.rating} out of 5`}</strong>
      {review.body ? <p>{review.body}</p> : null}
      <span className="small muted">
        {review.author_first_name}, {formatDate(review.created_at)}
      </span>
      {review.reply ? (
        <p className="small">
          <strong>Reply from the business:</strong> {review.reply.body}
        </p>
      ) : null}
    </li>
  );
}

/** PUB-06 Provider reviews, over the provider page. */
export default function ReviewsDrawer() {
  const { slug = "" } = useParams();
  const navigate = useNavigate();
  const query = useInfiniteQuery({
    queryKey: ["public-reviews", slug],
    queryFn: ({ pageParam }) => bookingApi.reviews(slug, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  });
  const reviews = query.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <Modal title="Reviews" onClose={() => navigate(`/p/${encodeURIComponent(slug)}`)}>
      {query.isPending ? <Skeleton rows={2} /> : null}
      {query.isError ? (
        <Notice
          tone="danger"
          role="alert"
          action={
            <Button variant="secondary" onClick={() => void query.refetch()}>
              {messages.retry}
            </Button>
          }
        >
          {messages.serverError}
        </Notice>
      ) : null}
      {query.isSuccess && reviews.length === 0 ? <p>{messages.noReviews}</p> : null}
      {reviews.length > 0 ? (
        <ul className="list">
          {reviews.map((r) => (
            <Review key={r.id} review={r} />
          ))}
        </ul>
      ) : null}
      <div className="cluster">
        {query.hasNextPage ? (
          <Button variant="secondary" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
            {messages.loadMore}
          </Button>
        ) : null}
        <Button variant="secondary" onClick={() => navigate(`/p/${encodeURIComponent(slug)}`)}>
          {messages.close}
        </Button>
      </div>
    </Modal>
  );
}
