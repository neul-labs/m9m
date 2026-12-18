package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"text/tabwriter"
	"time"

	"github.com/neul-labs/m9m/internal/cloudauth"
	"github.com/spf13/cobra"
)

// Neul login verbs (contracts/profiles.md in api-neullabs-com): login,
// logout, whoami, use and profiles behave identically in every Neul CLI.

var (
	loginProfile   string
	loginIssuer    string
	loginAPIURL    string
	loginNoBrowser bool
	loginAdmin     bool
	logoutProfile  string
	whoamiProfile  string
)

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Sign in to Neul (m9m cloud or a self-hosted server) with a device code",
	Long: `Sign in with the shared Neul login (OAuth device code). The tokens are stored in
~/.config/neul/credentials.json, shared with the other Neul CLIs, and the profile
becomes the current one. m9m keeps working locally without any login.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
		defer stop()
		st, err := cloudauth.Login(ctx, cloudauth.LoginOptions{
			Profile:   loginProfile,
			Issuer:    loginIssuer,
			APIURL:    loginAPIURL,
			NoBrowser: loginNoBrowser,
			Admin:     loginAdmin,
			Out:       cmd.ErrOrStderr(),
		})
		if err != nil {
			return err
		}
		if outputFlag == "json" {
			return printJSON(cmd, st)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Logged in to profile %q as %s (org %s). API: %s\n", st.Profile, orDash(st.Sub), orDash(st.Org), st.APIURL)
		return nil
	},
}

var logoutCmd = &cobra.Command{
	Use:          "logout",
	Short:        "Remove the stored Neul tokens for a profile",
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		res, err := cloudauth.Logout(cmd.Context(), logoutProfile)
		if err != nil {
			return err
		}
		if outputFlag == "json" {
			return printJSON(cmd, res)
		}
		if res.RevokeError != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not revoke the refresh token at the issuer: %s\n", res.RevokeError)
		}
		if res.Removed {
			fmt.Fprintf(cmd.OutOrStdout(), "Logged out of profile %q.\n", res.Profile)
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "Profile %q has no stored tokens.\n", res.Profile)
		}
		return nil
	},
}

var whoamiCmd = &cobra.Command{
	Use:          "whoami",
	Short:        "Show the profile, issuer, org, user and token expiry",
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		st, err := cloudauth.Status(whoamiProfile)
		if err != nil {
			return err
		}
		if st.Kind == cloudauth.KindLocal || st.AuthMethod == "api-key" {
			if outputFlag == "json" {
				return printJSON(cmd, st)
			}
			if st.Kind == cloudauth.KindLocal {
				fmt.Fprintf(cmd.OutOrStdout(), "Profile %q (local): not using a Neul login. Run `m9m login` to sign in.\n", st.Profile)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Profile %q: authenticating with M9M_API_KEY against %s.\n", st.Profile, st.APIURL)
			}
			return nil
		}
		w, err := cloudauth.Whoami(cmd.Context(), whoamiProfile)
		if err != nil {
			return err
		}
		if outputFlag == "json" {
			return printJSON(cmd, w)
		}
		out := cmd.OutOrStdout()
		if w.Warning != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w.Warning)
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintf(tw, "Profile:\t%s\n", w.Profile)
		fmt.Fprintf(tw, "Issuer:\t%s\n", w.Issuer)
		fmt.Fprintf(tw, "API:\t%s\n", w.APIURL)
		org := orDash(w.Org.ID)
		if w.Org.Name != "" {
			org = fmt.Sprintf("%s (%s)", w.Org.Name, w.Org.ID)
		}
		fmt.Fprintf(tw, "Org:\t%s\n", org)
		fmt.Fprintf(tw, "User:\t%s\n", orDash(w.Sub))
		if w.Email != "" {
			fmt.Fprintf(tw, "Email:\t%s\n", w.Email)
		}
		if len(w.Roles) > 0 {
			fmt.Fprintf(tw, "Roles:\t%v\n", w.Roles)
		}
		if w.Scp != "" {
			fmt.Fprintf(tw, "Scopes:\t%s\n", w.Scp)
		}
		if exp := w.ExpiresAt(); !exp.IsZero() {
			fmt.Fprintf(tw, "Token expires:\t%s (in %s)\n", exp.Local().Format(time.RFC3339), time.Until(exp).Round(time.Second))
		}
		fmt.Fprintf(tw, "Verified by issuer:\t%v\n", w.Verified)
		return tw.Flush()
	},
}

var useProfileCmd = &cobra.Command{
	Use:          "use <profile>",
	Short:        "Set the current Neul profile (local, cloud, or a self-hosted profile)",
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := cloudauth.Use(args[0]); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Current profile is now %q.\n", args[0])
		return nil
	},
}

var profilesCmd = &cobra.Command{
	Use:          "profiles",
	Short:        "List Neul profiles",
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		ps, err := cloudauth.Profiles()
		if err != nil {
			return err
		}
		if outputFlag == "json" {
			return printJSON(cmd, ps)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "\tPROFILE\tKIND\tLOGGED IN\tORG\tAPI")
		for _, p := range ps {
			mark := ""
			if p.Current {
				mark = "*"
			}
			if p.Active && !p.Current {
				mark = ">" // selected by --profile/env rather than "current"
			}
			loggedIn := "-"
			if p.Kind != cloudauth.KindLocal {
				loggedIn = fmt.Sprint(p.LoggedIn)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", mark, p.Name, p.Kind, loggedIn, orDash(p.Org), orDash(p.APIURL))
		}
		return tw.Flush()
	},
}

func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func init() {
	loginCmd.Flags().StringVar(&loginProfile, "profile", cloudauth.ProfileCloud, "Profile to sign in to")
	loginCmd.Flags().StringVar(&loginIssuer, "issuer", "", "Identity issuer URL (default: the profile's issuer, "+cloudauth.DefaultIssuer+" for cloud)")
	loginCmd.Flags().StringVar(&loginAPIURL, "api-url", "", "m9m API URL for the profile (default: "+cloudauth.DefaultAPIURL+" for cloud)")
	loginCmd.Flags().BoolVar(&loginAdmin, "admin", false, "Also request the m9m:admin scope (org admins only; without it an admin acts as a member)")
	loginCmd.Flags().BoolVar(&loginNoBrowser, "no-browser", false, "Print the verification URL instead of opening a browser")
	logoutCmd.Flags().StringVar(&logoutProfile, "profile", "", "Profile to log out of (default: the active profile)")
	whoamiCmd.Flags().StringVar(&whoamiProfile, "profile", "", "Profile to show (default: the active profile)")

	rootCmd.AddCommand(loginCmd, logoutCmd, whoamiCmd, useProfileCmd, profilesCmd)
}
