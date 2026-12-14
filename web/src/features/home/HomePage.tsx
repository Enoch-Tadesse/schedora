import { ButtonLink } from "../../components/Button";
import { useMe } from "../auth/useAuth";

/** PUB-01 Home. Search and discovery arrive in S10; this holds the address and the welcome. */
export function HomePage() {
  const { data: user } = useMe();

  return (
    <section className="page">
      <header className="page__header">
        <h1>{user ? `Welcome back, ${user.display_name}` : "Book a time without calling"}</h1>
        <p className="page__lede">Salons, barbers, clinics and tutors across Ethiopia, with real availability.</p>
      </header>
      {user ? (
        <div className="cluster">
          <ButtonLink to="/bookings">My bookings</ButtonLink>
          <ButtonLink to="/account" variant="secondary">
            Account
          </ButtonLink>
        </div>
      ) : null}
    </section>
  );
}
